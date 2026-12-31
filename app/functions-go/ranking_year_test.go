package gofunctions

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
)

func TestYearBounds_JST(t *testing.T) {
	for _, tc := range []struct {
		name    string
		now     time.Time
		wantKey string
	}{
		{"年の途中", time.Date(2026, 7, 22, 15, 0, 0, 0, jst), "2026"},
		{"大晦日の最後", time.Date(2026, 12, 31, 23, 59, 59, 0, jst), "2026"},
		{"元日0時ちょうど", time.Date(2027, 1, 1, 0, 0, 0, 0, jst), "2027"},
		// UTC 12/31 15:00 は JST 1/1 0:00。日本時間で年が変わる。
		{"UTCではまだ大晦日", time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC), "2027"},
		{"UTCで年が変わる直前(JSTは元日の朝)", time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC), "2027"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, key := yearBounds(tc.now)
			if key != tc.wantKey {
				t.Errorf("key = %q, want %q", key, tc.wantKey)
			}
			y, _ := strconv.Atoi(tc.wantKey)
			if !start.Equal(time.Date(y, 1, 1, 0, 0, 0, 0, jst)) {
				t.Errorf("start = %v", start)
			}
		})
	}
}

func TestYearBaseCatchUp(t *testing.T) {
	yearStart := time.Date(2027, 1, 1, 0, 0, 0, 0, jst)
	jan := yearStart
	mar := time.Date(2027, 3, 1, 0, 0, 0, 0, jst)
	apr := time.Date(2027, 4, 1, 0, 0, 0, 0, jst)

	// 基準が無い: 年初から作る。1月は年初=月初なので足すものは無い。
	from, reset, need := yearBaseCatchUp(nil, yearStart, "2027", jan)
	if !reset || need || !from.Equal(yearStart) {
		t.Errorf("基準なし・1月: from=%v reset=%v need=%v", from, reset, need)
	}
	// 基準が無い状態で3月: 年初〜3月の頭を足す。
	from, reset, need = yearBaseCatchUp(nil, yearStart, "2027", mar)
	if !reset || !need || !from.Equal(yearStart) {
		t.Errorf("基準なし・3月: from=%v reset=%v need=%v", from, reset, need)
	}
	// 追いついている: 何もしない。
	base := &yearBaseDoc{YearKey: "2027", Through: mar}
	if _, reset, need = yearBaseCatchUp(base, yearStart, "2027", mar); reset || need {
		t.Errorf("追いついているのに reset=%v need=%v", reset, need)
	}
	// 月が変わった: 基準の Through から今月の頭までを足す(作り直さない)。
	from, reset, need = yearBaseCatchUp(base, yearStart, "2027", apr)
	if reset || !need || !from.Equal(mar) {
		t.Errorf("月替わり: from=%v reset=%v need=%v", from, reset, need)
	}
	// 年が変わった: 前の年の基準は捨てて作り直す。
	old := &yearBaseDoc{YearKey: "2026", Through: time.Date(2026, 12, 1, 0, 0, 0, 0, jst)}
	from, reset, need = yearBaseCatchUp(old, yearStart, "2027", jan)
	if !reset || need || !from.Equal(yearStart) {
		t.Errorf("年替わり: from=%v reset=%v need=%v", from, reset, need)
	}
	// Through が今月の頭より先(時計の巻き戻り等): 信用せず作り直す。
	ahead := &yearBaseDoc{YearKey: "2027", Through: apr}
	if _, reset, _ = yearBaseCatchUp(ahead, yearStart, "2027", mar); !reset {
		t.Error("Through が先に進みすぎている基準は作り直すべき")
	}
}

func TestYearTotals(t *testing.T) {
	got := yearTotals(map[string]int64{"a": 100, "b": 5}, map[string]int64{"a": 20, "c": 7})
	want := map[string]int64{"a": 120, "b": 5, "c": 7}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for id, v := range want {
		if got[id] != v {
			t.Errorf("%s = %d, want %d", id, got[id], v)
		}
	}
	// 基準が nil(1月)でも今月ぶんだけで出る。
	if got := yearTotals(nil, map[string]int64{"a": 3}); got["a"] != 3 {
		t.Errorf("基準なし: %+v", got)
	}
}

func TestCurrentYearRankings_DropsStaleYear(t *testing.T) {
	doc := yearRankingCacheDoc{
		BattleYearKey:   "2027",
		BattleYearTop:   []periodEntry{{ScreenName: "a", Value: 9, Rank: 1}},
		BattleYearRanks: []periodRankEntry{{ScreenName: "a", Value: 9, Rank: 1}},
		// ぽいんとは前の年の値が残っている(年明け直後、まだ集計回が来ていない)。
		PointsYearKey:   "2026",
		PointsYearTop:   []periodEntry{{ScreenName: "b", Value: 99999, Rank: 1}},
		PointsYearRanks: []periodRankEntry{{ScreenName: "b", Value: 99999, Rank: 1}},
	}
	battle, points := currentYearRankings(doc, "2027")
	if len(battle.top) != 1 || len(battle.ranks) != 1 {
		t.Errorf("今の年の値は出すべき: %+v", battle)
	}
	if len(points.top) != 0 || len(points.ranks) != 0 {
		t.Errorf("前の年の値を今年の年間として出してはいけない: %+v", points)
	}
}

func TestYearRankResults(t *testing.T) {
	battle := []periodScore{{ID: "a", Value: 50}, {ID: "b", Value: 50}, {ID: "c", Value: 10}}
	points := []periodScore{{ID: "c", Value: 7}, {ID: "d", Value: 3}}
	got := yearRankResults(battle, points)
	if got["a"].BattleRank != 1 || got["b"].BattleRank != 1 || got["c"].BattleRank != 3 {
		t.Errorf("同点は同じ順位、次は人数ぶん飛ぶ: %+v", got)
	}
	if got["c"].PointsRank != 1 || got["c"].PointsValue != 7 || got["c"].BattleValue != 10 {
		t.Errorf("両方の指標に居る人は両方入る: %+v", got["c"])
	}
	if got["d"].BattleRank != 0 || got["d"].PointsRank != 2 {
		t.Errorf("片方だけの人は、無い方が 0: %+v", got["d"])
	}
	if len(got) != 4 {
		t.Errorf("人数が違う: %+v", got)
	}
}

func TestDetectClosings_YearRollover(t *testing.T) {
	// 2027/1/1(金)。月と年が変わる。週(12/28〜)は変わらない。
	state := &periodStateDoc{WeekKey: "2026-12-28", MonthKey: "2026-12", YearKey: "2026"}
	closings := detectClosings(state, "2026-12-28", "2027-01", "2027")
	if len(closings) != 2 || closings[0].Type != "month" || closings[1].Type != "year" {
		t.Fatalf("月と年を締める: %+v", closings)
	}
	y := closings[1]
	if y.Key != "2026" ||
		!y.Start.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, jst)) ||
		!y.End.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, jst)) {
		t.Errorf("年の範囲が違う: %+v", y)
	}
	// 年のキーがまだ無い(年間を入れた後の最初の実行)なら、キーの変化では締めない。
	state = &periodStateDoc{WeekKey: "2026-12-28", MonthKey: "2027-01"}
	if got := detectClosings(state, "2026-12-28", "2027-01", "2027"); len(got) != 0 {
		t.Errorf("年のキーが空なら締めない: %+v", got)
	}
}

func TestBattleSince(t *testing.T) {
	y2026 := time.Date(2026, 1, 1, 0, 0, 0, 0, jst)
	if got := battleSince(y2026, y2026.AddDate(1, 0, 0)); got != "2026-07-01" {
		t.Errorf("2026年の年間は7月以降の集計: %q", got)
	}
	y2027 := time.Date(2027, 1, 1, 0, 0, 0, 0, jst)
	if got := battleSince(y2027, y2027.AddDate(1, 0, 0)); got != "" {
		t.Errorf("2027年は全期間: %q", got)
	}
	// 2026年7月の月間はログの始まりちょうどから。途中からではない。
	july := time.Date(2026, 7, 1, 0, 0, 0, 0, jst)
	if got := battleSince(july, july.AddDate(0, 1, 0)); got != "" {
		t.Errorf("2026年7月は全期間: %q", got)
	}
}

func TestYearPeriodHelpers(t *testing.T) {
	y := time.Date(2026, 1, 1, 0, 0, 0, 0, jst)
	if got := periodLabel("year", y, y.AddDate(1, 0, 0)); got != "2026年" {
		t.Errorf("年の見出し = %q", got)
	}
	if got := y.Format(periodKeyLayout("year")); got != "2026" {
		t.Errorf("年のキー = %q", got)
	}
	if archiveDocID("year", "2026") != "year_2026" {
		t.Error("年の保存先IDが違う")
	}
	if archiveTopLimitFor("year") != 100 || archiveTopLimitFor("week") != 10 || archiveTopLimitFor("month") != 10 {
		t.Error("表示情報つきで残す件数が違う")
	}
}

// seedYearLog はテスト用のユーザーと獲得ログを1件作る。
func seedYearLog(t *testing.T, client *firestore.Client, prefix, collection, id string, point int64, at time.Time) {
	t.Helper()
	ctx := context.Background()
	userRef := client.Collection("users").Doc(prefix + id)
	if _, err := userRef.Set(ctx, map[string]interface{}{"screen_name": "screen" + prefix + id}, firestore.MergeAll); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	logRef, _, err := userRef.Collection(collection).Add(ctx, map[string]interface{}{
		"add_point": point, "timestamp": at,
	})
	if err != nil {
		t.Fatalf("seed %s: %v", collection, err)
	}
	// 同じエミュレータでもう一度流しても積み増されないよう、後片付けする。
	t.Cleanup(func() {
		logRef.Delete(context.Background())
		userRef.Delete(context.Background())
	})
}

func TestClosePeriod_Year(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	// 他のテストのログと混ざらない年を使う。
	prefix := "TestClosePeriodYear_"
	start := time.Date(2019, 1, 1, 0, 0, 0, 0, jst)
	end := start.AddDate(1, 0, 0)

	seedYearLog(t, client, prefix, "sanpai_logs", "a", 30, start.Add(time.Hour))   // 元日
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 40, end.Add(-time.Hour))    // 大晦日の23時
	seedYearLog(t, client, prefix, "sanpai_logs", "b", 50, start.AddDate(0, 6, 0)) // 7月
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 999, end.Add(time.Hour))    // 翌年。入ってはいけない
	seedYearLog(t, client, prefix, "sanpai_logs", "b", 999, start.Add(-time.Hour)) // 前年。入ってはいけない
	seedYearLog(t, client, prefix, battleLogsCollection, "b", 400, start.AddDate(0, 3, 0))
	seedYearLog(t, client, prefix, battleLogsCollection, "c", 100, start.AddDate(0, 9, 0))
	seedYearLog(t, client, prefix, battleLogsCollection, "c", 5000, end.Add(time.Minute)) // 翌年

	profiles := map[string]rankingProfile{}
	for _, id := range []string{"a", "b", "c"} {
		profiles[prefix+id] = rankingProfile{DisplayName: id, ScreenName: "screen" + prefix + id}
	}
	t.Cleanup(func() {
		client.Collection("ranking_archive").Doc("year_2019").Delete(context.Background())
	})

	if err := closePeriod(ctx, client, "year", "2019", start, end, profiles); err != nil {
		t.Fatalf("closePeriod: %v", err)
	}

	snap, err := client.Collection("ranking_archive").Doc("year_2019").Get(ctx)
	if err != nil {
		t.Fatalf("アーカイブが作られていない: %v", err)
	}
	var doc rankingArchiveDoc
	if err := snap.DataTo(&doc); err != nil {
		t.Fatalf("DataTo: %v", err)
	}
	if doc.PeriodType != "year" || doc.PeriodKey != "2019" {
		t.Errorf("期間の記録が違う: %+v", doc)
	}
	// ぽいんと: a = 30+40 = 70(年の最初と最後の1時間も入る)、b = 50
	if len(doc.PointsTop) != 2 || doc.PointsTop[0].ScreenName != "screen"+prefix+"a" || doc.PointsTop[0].Value != 70 || doc.PointsTop[1].Value != 50 {
		t.Errorf("年間ぽいんとの確定順位が違う(年の外のログが混ざっていないか): %+v", doc.PointsTop)
	}
	if len(doc.BattleTop) != 2 || doc.BattleTop[0].ScreenName != "screen"+prefix+"b" || doc.BattleTop[0].Value != 400 || doc.BattleTop[1].Value != 100 {
		t.Errorf("年間せんとうりょくの確定順位が違う: %+v", doc.BattleTop)
	}

	userField := func(id, path string) int64 {
		t.Helper()
		s, err := client.Collection("users").Doc(prefix + id).Get(ctx)
		if err != nil {
			t.Fatalf("get user %s: %v", id, err)
		}
		v, err := s.DataAt(path)
		if err != nil {
			t.Fatalf("%s に %s が無い: %v", id, path, err)
		}
		n, _ := v.(int64)
		return n
	}
	// 入賞称号(年間)
	if userField("a", "crowns.year_points_first.count") != 1 ||
		userField("b", "crowns.year_points_second.count") != 1 ||
		userField("b", "crowns.year_battle_first.count") != 1 ||
		userField("c", "crowns.year_battle_second.count") != 1 {
		t.Error("年間の入賞称号が付いていない")
	}
	// 全員ぶんの年間順位が本人の記録に残る。片方の指標だけの人は、無い方が 0。
	if userField("a", "year_ranks.2019.points_rank") != 1 || userField("a", "year_ranks.2019.points_value") != 70 ||
		userField("a", "year_ranks.2019.battle_rank") != 0 {
		t.Error("a の年間順位が違う")
	}
	if userField("b", "year_ranks.2019.points_rank") != 2 || userField("b", "year_ranks.2019.battle_rank") != 1 ||
		userField("b", "year_ranks.2019.battle_value") != 400 {
		t.Error("b の年間順位が違う")
	}
	if userField("c", "year_ranks.2019.battle_rank") != 2 {
		t.Error("c の年間順位が違う")
	}

	// 同じ年をもう一度締めても(途中で落ちてやり直した場合)称号は増えない。
	if err := closePeriod(ctx, client, "year", "2019", start, end, profiles); err != nil {
		t.Fatalf("closePeriod 2: %v", err)
	}
	if userField("a", "crowns.year_points_first.count") != 1 || userField("b", "crowns.year_battle_first.count") != 1 {
		t.Error("同じ年の締めをやり直して称号が増えてはいけない")
	}
	if userField("a", "year_ranks.2019.points_value") != 70 {
		t.Error("やり直しで年間順位が変わってはいけない")
	}
}

func TestClosePeriod_YearKeepsTop100(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	prefix := "TestClosePeriodYearTop_"
	start := time.Date(2017, 1, 1, 0, 0, 0, 0, jst)
	end := start.AddDate(1, 0, 0)
	profiles := map[string]rankingProfile{}
	bw := client.BulkWriter(ctx)
	for i := 0; i < 105; i++ {
		id := prefix + strconv.Itoa(i)
		profiles[id] = rankingProfile{DisplayName: id, ScreenName: "screen" + id}
		ref := client.Collection("users").Doc(id)
		bw.Set(ref, map[string]interface{}{"screen_name": "screen" + id}, firestore.MergeAll)
		bw.Create(ref.Collection("sanpai_logs").NewDoc(), map[string]interface{}{
			"add_point": int64(1000 - i), "timestamp": start.AddDate(0, 0, i),
		})
	}
	bw.End()
	t.Cleanup(func() {
		bg := context.Background()
		client.Collection("ranking_archive").Doc("year_2017").Delete(bg)
		for id := range profiles {
			ref := client.Collection("users").Doc(id)
			if docs, err := ref.Collection("sanpai_logs").Documents(bg).GetAll(); err == nil {
				for _, d := range docs {
					d.Ref.Delete(bg)
				}
			}
			ref.Delete(bg)
		}
	})

	if err := closePeriod(ctx, client, "year", "2017", start, end, profiles); err != nil {
		t.Fatalf("closePeriod: %v", err)
	}
	snap, err := client.Collection("ranking_archive").Doc("year_2017").Get(ctx)
	if err != nil {
		t.Fatalf("アーカイブが作られていない: %v", err)
	}
	var doc rankingArchiveDoc
	if err := snap.DataTo(&doc); err != nil {
		t.Fatalf("DataTo: %v", err)
	}
	if len(doc.PointsTop) != 100 {
		t.Errorf("年間は上位100件を表示情報つきで残す: %d", len(doc.PointsTop))
	}
	if len(doc.PointsRanks) != 105 {
		t.Errorf("全員ぶんの順位を残す: %d", len(doc.PointsRanks))
	}
	// 101位以下の人にも本人の記録に順位が残る。
	s, err := client.Collection("users").Doc(prefix + "104").Get(ctx)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if v, err := s.DataAt("year_ranks.2017.points_rank"); err != nil || v.(int64) != 105 {
		t.Errorf("105位の人の年間順位 = %v (%v)", v, err)
	}
}

func TestGrantCrown_SamePeriodOnlyOnce(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	id := "TestGrantCrownOnce_a"
	ref := client.Collection("users").Doc(id)
	if _, err := ref.Set(ctx, map[string]interface{}{"screen_name": "x"}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	count := func() int64 {
		s, err := ref.Get(ctx)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		v, err := s.DataAt("crowns.week_battle_first.count")
		if err != nil {
			return 0
		}
		n, _ := v.(int64)
		return n
	}
	t.Cleanup(func() { ref.Delete(context.Background()) })
	grantCrown(ctx, client, "week_battle_first", "2026-03-02", []string{id})
	grantCrown(ctx, client, "week_battle_first", "2026-03-02", []string{id})
	if got := count(); got != 1 {
		t.Errorf("同じ期間は1回だけ: %d", got)
	}
	grantCrown(ctx, client, "week_battle_first", "2026-03-09", []string{id})
	if got := count(); got != 2 {
		t.Errorf("次の期間では増える: %d", got)
	}
	// users に居ない ID でも落ちない(ドキュメントが出来て付く)。
	ghost := "TestGrantCrownOnce_ghost"
	t.Cleanup(func() { client.Collection("users").Doc(ghost).Delete(context.Background()) })
	grantCrown(ctx, client, "week_battle_first", "2026-03-02", []string{ghost})
}

func TestAdvanceYearBase(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	// 基準のドキュメントは1つだけなので、元の内容を退避して終わったら戻す。
	baseRef := client.Collection("cache_data").Doc(yearBaseDocID)
	if prev, err := baseRef.Get(ctx); err == nil {
		data := prev.Data()
		t.Cleanup(func() { baseRef.Set(context.Background(), data) })
	} else {
		t.Cleanup(func() { baseRef.Delete(context.Background()) })
	}

	prefix := "TestAdvanceYearBase_"
	yearStart := time.Date(2018, 1, 1, 0, 0, 0, 0, jst)
	feb := time.Date(2018, 2, 1, 0, 0, 0, 0, jst)
	mar := time.Date(2018, 3, 1, 0, 0, 0, 0, jst)
	apr := time.Date(2018, 4, 1, 0, 0, 0, 0, jst)
	a, b := prefix+"a", prefix+"b"

	seedYearLog(t, client, prefix, "sanpai_logs", "a", 10, yearStart.Add(time.Hour))   // 1月
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 20, feb.Add(time.Hour))         // 2月
	seedYearLog(t, client, prefix, "sanpai_logs", "b", 5, mar.Add(time.Hour))          // 3月
	seedYearLog(t, client, prefix, battleLogsCollection, "a", 100, feb.Add(time.Hour)) // 2月
	seedYearLog(t, client, prefix, battleLogsCollection, "b", 300, mar.Add(time.Hour)) // 3月
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 999, yearStart.Add(-time.Hour)) // 前年

	// 3月に初めて動く: 1月と2月が基準に入る。3月(今月)は入らない。
	base, err := advanceYearBase(ctx, client, yearStart, "2018", mar)
	if err != nil {
		t.Fatalf("advanceYearBase: %v", err)
	}
	if base.Points[a] != 30 || base.Points[b] != 0 || base.Battle[a] != 100 || base.Battle[b] != 0 {
		t.Errorf("1〜2月ぶんの基準が違う: %+v", base)
	}
	if !base.Through.Equal(mar) || base.YearKey != "2018" {
		t.Errorf("Through / YearKey が違う: %+v", base)
	}

	// 同じ月にもう一度: 変わらない(読み直さない・二重に足さない)。
	base, err = advanceYearBase(ctx, client, yearStart, "2018", mar)
	if err != nil {
		t.Fatalf("advanceYearBase 2: %v", err)
	}
	if base.Points[a] != 30 || base.Battle[a] != 100 {
		t.Errorf("同じ月で基準が変わった: %+v", base)
	}

	// 4月になった: 3月ぶんだけが足される。
	base, err = advanceYearBase(ctx, client, yearStart, "2018", apr)
	if err != nil {
		t.Fatalf("advanceYearBase 3: %v", err)
	}
	if base.Points[a] != 30 || base.Points[b] != 5 || base.Battle[a] != 100 || base.Battle[b] != 300 {
		t.Errorf("3月ぶんを足した基準が違う: %+v", base)
	}

	// 保存されたものを読み直しても同じ。
	saved, err := loadYearBase(ctx, client)
	if err != nil || saved == nil {
		t.Fatalf("loadYearBase: %v %v", saved, err)
	}
	if saved.Points[b] != 5 || saved.Battle[b] != 300 || !saved.Through.Equal(apr) {
		t.Errorf("保存された基準が違う: %+v", saved)
	}

	// 年が変わった(翌年の1月): 空から作り直す。
	next := time.Date(2019, 1, 1, 0, 0, 0, 0, jst)
	base, err = advanceYearBase(ctx, client, next, "2019", next)
	if err != nil {
		t.Fatalf("advanceYearBase 4: %v", err)
	}
	if base.YearKey != "2019" || len(base.Points) != 0 || len(base.Battle) != 0 || !base.Through.Equal(next) {
		t.Errorf("年替わりで基準が空になっていない: %+v", base)
	}
}

func TestCloseOne_YearAlreadyArchivedIsSkipped(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	// rankingCloseRetryGo が先に締めた年は、こちらでは読み直さない。
	ref := client.Collection("ranking_archive").Doc("year_2016")
	if _, err := ref.Set(ctx, map[string]interface{}{"period_type": "year", "period_key": "2016", "marker": "kept"}); err != nil {
		t.Fatalf("seed archive: %v", err)
	}
	t.Cleanup(func() { ref.Delete(context.Background()) })

	start := time.Date(2016, 1, 1, 0, 0, 0, 0, jst)
	c := periodClosing{Type: "year", Key: "2016", Start: start, End: start.AddDate(1, 0, 0)}
	if err := closeOne(ctx, client, c, map[string]rankingProfile{}); err != nil {
		t.Fatalf("closeOne: %v", err)
	}
	snap, err := ref.Get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if v, _ := snap.DataAt("marker"); v != "kept" {
		t.Errorf("締め済みのアーカイブを作り直してはいけない: %v", snap.Data())
	}
}

func TestClosePeriodWithin_ReadTimeoutWritesNothing(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	prefix := "TestClosePeriodTimeout_"
	start := time.Date(2015, 1, 1, 0, 0, 0, 0, jst)
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 10, start.Add(time.Hour))
	ref := client.Collection("ranking_archive").Doc("year_2015")
	ref.Delete(ctx)
	t.Cleanup(func() { ref.Delete(context.Background()) })

	// 読み取りが時間内に終わらなければエラーで戻り、何も書かない。
	profiles := map[string]rankingProfile{prefix + "a": {ScreenName: "screen" + prefix + "a"}}
	err := closePeriodWithin(ctx, client, time.Nanosecond, "year", "2015", start, start.AddDate(1, 0, 0), profiles)
	if err == nil {
		t.Fatal("読み取りが打ち切られたらエラーを返すべき")
	}
	if _, err := ref.Get(ctx); err == nil {
		t.Error("打ち切られた締めでアーカイブを作ってはいけない")
	}
	s, err := client.Collection("users").Doc(prefix + "a").Get(ctx)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if _, err := s.DataAt("year_ranks"); err == nil {
		t.Error("打ち切られた締めで年間順位を書いてはいけない")
	}
}

func TestFirstRunYearClosing(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	// 年のキーが既にある: 初回ではないので何もしない。
	c, err := firstRunYearClosing(ctx, client, &periodStateDoc{YearKey: "2030"}, time.Date(2031, 1, 1, 0, 0, 0, 0, jst))
	if err != nil || c != nil {
		t.Errorf("初回でなければ締めない: %+v %v", c, err)
	}
	// 2026年のうちに入れた: 前の年(2025)は年間ランキングの対象外なので締めない。
	c, err = firstRunYearClosing(ctx, client, &periodStateDoc{}, time.Date(2026, 1, 1, 0, 0, 0, 0, jst))
	if err != nil || c != nil {
		t.Errorf("2025年は締めない: %+v %v", c, err)
	}
	// 年が明けてから入れた: 前の年のアーカイブが無ければ締める。
	yearStart := time.Date(2031, 1, 1, 0, 0, 0, 0, jst)
	ref := client.Collection("ranking_archive").Doc("year_2030")
	ref.Delete(ctx)
	t.Cleanup(func() { ref.Delete(context.Background()) })
	c, err = firstRunYearClosing(ctx, client, &periodStateDoc{}, yearStart)
	if err != nil || c == nil {
		t.Fatalf("前の年を締めるべき: %+v %v", c, err)
	}
	if c.Type != "year" || c.Key != "2030" ||
		!c.Start.Equal(time.Date(2030, 1, 1, 0, 0, 0, 0, jst)) || !c.End.Equal(yearStart) {
		t.Errorf("締める年が違う: %+v", c)
	}
	// 既にアーカイブがあれば締めない。
	if _, err := ref.Set(ctx, map[string]interface{}{"period_type": "year", "period_key": "2030"}); err != nil {
		t.Fatalf("seed archive: %v", err)
	}
	c, err = firstRunYearClosing(ctx, client, &periodStateDoc{}, yearStart)
	if err != nil || c != nil {
		t.Errorf("アーカイブがあれば締めない: %+v %v", c, err)
	}
}

func TestRanking_YearInResponse(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	docID := "ranking_cache_TestRanking_YearInResponse"
	if _, err := client.Collection("cache_data").Doc(docID).Set(ctx, map[string]interface{}{
		"ranking": []map[string]interface{}{
			{"display_name": "a", "screen_name": "a", "image_path": "", "battle_point": int64(1), "rank": int64(1)},
		},
		"points_ranking": []map[string]interface{}{},
	}); err != nil {
		t.Fatalf("seed ranking cache: %v", err)
	}
	if _, err := client.Collection("cache_data").Doc(docID+yearCacheDocSuffix).Set(ctx, map[string]interface{}{
		"battle_year_key": "2027",
		"battle_year_top": []map[string]interface{}{
			{"display_name": "王者", "screen_name": "winner", "image_path": "", "value": int64(9000), "rank": int64(1)},
		},
		"battle_year_ranks": []map[string]interface{}{
			{"screen_name": "winner", "value": int64(9000), "rank": int64(1)},
			{"screen_name": "outsider", "value": int64(3), "rank": int64(250)},
		},
		// 前の年の値が残っているぽいんと
		"points_year_key": "2026",
		"points_year_top": []map[string]interface{}{
			{"display_name": "去年の人", "screen_name": "old", "image_path": "", "value": int64(77777), "rank": int64(1)},
		},
		"points_year_ranks": []map[string]interface{}{
			{"screen_name": "outsider", "value": int64(77), "rank": int64(9)},
		},
	}); err != nil {
		t.Fatalf("seed year cache: %v", err)
	}

	now := time.Date(2027, 1, 1, 0, 30, 0, 0, jst)
	out, err := buildRankingResponseFromDoc(ctx, client, docID, "outsider", now)
	if err != nil {
		t.Fatalf("buildRankingResponseFromDoc: %v", err)
	}
	by := out.Periods["battle_year"]
	if len(by.Ranking) != 1 || by.Ranking[0].ScreenName != "winner" || by.Ranking[0].Value != 9000 {
		t.Errorf("battle_year の上位が違う: %+v", by.Ranking)
	}
	if by.MyRank == nil || by.MyRank.Rank != 250 {
		t.Errorf("圏外でも年間の my_rank が引けるべき: %+v", by.MyRank)
	}
	py := out.Periods["points_year"]
	if len(py.Ranking) != 0 || py.MyRank != nil {
		t.Errorf("前の年の値を今年の年間として返してはいけない: %+v", py)
	}
}

func TestRankingUpdate_WritesYearRanking(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	for _, ref := range []*firestore.DocumentRef{
		client.Collection("cache_data").Doc(periodStateDocID),
		client.Collection("cache_data").Doc("ranking_cache"),
		client.Collection("cache_data").Doc("ranking_cache" + yearCacheDocSuffix),
		client.Collection("cache_data").Doc(yearBaseDocID),
	} {
		keepDoc(t, ref)
	}

	// 今この瞬間に伸びたログを1件。年間 = 基準(先月まで) + 今月ぶん に入るはず。
	id := "TestRankingUpdateYear_a"
	t.Cleanup(func() {
		bg := context.Background()
		ref := client.Collection("users").Doc(id)
		if docs, err := ref.Collection(battleLogsCollection).Documents(bg).GetAll(); err == nil {
			for _, d := range docs {
				d.Ref.Delete(bg)
			}
		}
		ref.Delete(bg)
	})
	if _, err := client.Collection("users").Doc(id).Set(ctx, map[string]interface{}{
		"display_name": "年間の人",
		"screen_name":  "screenTestRankingUpdateYear_a",
		"image_path":   "",
		"status":       map[string]interface{}{"total": int64(12345)},
		"exp":          int64(10),
	}); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	now := rankingNow()
	if _, _, err := client.Collection("users").Doc(id).Collection(battleLogsCollection).Add(ctx, map[string]interface{}{
		"add_point": int64(4321), "timestamp": now,
	}); err != nil {
		t.Fatalf("seed battle log: %v", err)
	}

	if err := runRankingUpdate(ctx, client); err != nil {
		t.Fatalf("runRankingUpdate: %v", err)
	}

	snap, err := client.Collection("cache_data").Doc("ranking_cache" + yearCacheDocSuffix).Get(ctx)
	if err != nil {
		t.Fatalf("年間ランキングのキャッシュが作られていない: %v", err)
	}
	var doc yearRankingCacheDoc
	if err := snap.DataTo(&doc); err != nil {
		t.Fatalf("DataTo: %v", err)
	}
	_, yearKey := yearBounds(now)
	if doc.BattleYearKey != yearKey {
		t.Errorf("battle_year_key = %q, want %q", doc.BattleYearKey, yearKey)
	}
	found := false
	for _, r := range doc.BattleYearRanks {
		if r.ScreenName == "screenTestRankingUpdateYear_a" {
			found = true
			if r.Value < 4321 {
				t.Errorf("年間の値に今月ぶんが入っていない: %+v", r)
			}
		}
	}
	if !found {
		t.Errorf("年間せんとうりょくに載っていない: %d 件", len(doc.BattleYearRanks))
	}

	// 配信側からも年間が引ける。
	out, err := buildRankingResponse(ctx, client, "screenTestRankingUpdateYear_a")
	if err != nil {
		t.Fatalf("buildRankingResponse: %v", err)
	}
	if my := out.Periods["battle_year"].MyRank; my == nil || my.Value < 4321 {
		t.Errorf("年間の my_rank が引けない: %+v", my)
	}
}

func TestRunRankingCloseRetry_ClosesPreviousYear(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	// 2029/1/5 に実行 → 前の年は 2028。
	now := time.Date(2029, 1, 5, 2, 0, 0, 0, jst)
	prefix := "TestCloseRetryYear_"
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 15, time.Date(2028, 5, 5, 12, 0, 0, 0, jst))
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 999, now) // 2029年。入ってはいけない
	if _, err := client.Collection("users").Doc(prefix+"a").Set(ctx, map[string]interface{}{"display_name": "A"}, firestore.MergeAll); err != nil {
		t.Fatalf("seed: %v", err)
	}
	for _, docID := range []string{"year_2028", "week_2028-12-25"} {
		ref := client.Collection("ranking_archive").Doc(docID)
		ref.Delete(ctx)
		t.Cleanup(func() { ref.Delete(context.Background()) })
	}

	if err := runRankingCloseRetry(ctx, client, now); err != nil {
		t.Fatalf("runRankingCloseRetry: %v", err)
	}
	snap, err := client.Collection("ranking_archive").Doc("year_2028").Get(ctx)
	if err != nil {
		t.Fatalf("前の年のアーカイブが作られていない: %v", err)
	}
	var doc rankingArchiveDoc
	if err := snap.DataTo(&doc); err != nil {
		t.Fatalf("DataTo: %v", err)
	}
	if len(doc.PointsTop) != 1 || doc.PointsTop[0].Value != 15 {
		t.Errorf("前の年の確定値が違う: %+v", doc.PointsTop)
	}
}

// keepDoc は共有のドキュメントを退避し、テストが終わったら元に戻す。
func keepDoc(t *testing.T, ref *firestore.DocumentRef) {
	t.Helper()
	snap, err := ref.Get(context.Background())
	if err == nil {
		data := snap.Data()
		t.Cleanup(func() { ref.Set(context.Background(), data) })
		return
	}
	t.Cleanup(func() { ref.Delete(context.Background()) })
}

// 年が明けてから年間ランキングが入った場合(状態に年のキーがまだ無い)。
// 最初の実行で前の年(2026年)が締められ、新しい年の年間ランキングが始まる。
func TestAppendPeriodRankings_FirstRunAfterNewYearClosesPreviousYear(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	stateRef := client.Collection("cache_data").Doc(periodStateDocID)
	archiveRef := client.Collection("ranking_archive").Doc("year_2026")
	yearCacheRef := client.Collection("cache_data").Doc("ranking_cache" + yearCacheDocSuffix)
	for _, ref := range []*firestore.DocumentRef{stateRef, archiveRef, yearCacheRef, client.Collection("cache_data").Doc(yearBaseDocID)} {
		keepDoc(t, ref)
	}
	archiveRef.Delete(ctx)

	// 2027/1/1(金)0:30。週(12/28〜)と月(1月)は既に今の期間で、年のキーだけ無い。
	now := time.Date(2027, 1, 1, 0, 30, 0, 0, jst)
	if err := savePeriodState(ctx, client, &periodStateDoc{WeekKey: "2026-12-28", MonthKey: "2027-01"}); err != nil {
		t.Fatalf("seed state: %v", err)
	}

	prefix := "TestFirstRunYear_"
	id := prefix + "a"
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 50, time.Date(2026, 8, 1, 12, 0, 0, 0, jst))
	seedYearLog(t, client, prefix, battleLogsCollection, "a", 70, time.Date(2026, 9, 1, 12, 0, 0, 0, jst))
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 3, time.Date(2027, 1, 1, 0, 10, 0, 0, jst)) // 新しい年
	// 順位に載るのはこのテストのユーザーだけ(表示情報を渡した人だけが載る)。
	users := []rankingUpdateUserDoc{{ID: id, DisplayName: "A", ScreenName: "screen" + id}}

	data := map[string]interface{}{}
	if err := appendPeriodRankings(ctx, client, data, users, users, now); err != nil {
		t.Fatalf("appendPeriodRankings: %v", err)
	}

	snap, err := archiveRef.Get(ctx)
	if err != nil {
		t.Fatalf("2026年が締められていない: %v", err)
	}
	var doc rankingArchiveDoc
	if err := snap.DataTo(&doc); err != nil {
		t.Fatalf("DataTo: %v", err)
	}
	if len(doc.PointsTop) != 1 || doc.PointsTop[0].Value != 50 || len(doc.BattleTop) != 1 || doc.BattleTop[0].Value != 70 {
		t.Errorf("2026年の確定値が違う(2027年のログが混ざっていないか): %+v / %+v", doc.PointsTop, doc.BattleTop)
	}
	if !doc.StartsAt.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, jst)) || !doc.EndsAt.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, jst)) {
		t.Errorf("年の範囲が違う: %v 〜 %v", doc.StartsAt, doc.EndsAt)
	}

	crownCount := func() int64 {
		t.Helper()
		s, err := client.Collection("users").Doc(id).Get(ctx)
		if err != nil {
			t.Fatalf("get user: %v", err)
		}
		v, err := s.DataAt("crowns.year_points_first.count")
		if err != nil {
			return 0
		}
		n, _ := v.(int64)
		return n
	}
	if crownCount() != 1 {
		t.Errorf("年間ぽいんと王が付いていない: %d", crownCount())
	}

	state, err := loadPeriodState(ctx, client)
	if err != nil {
		t.Fatalf("loadPeriodState: %v", err)
	}
	if state.YearKey != "2027" {
		t.Errorf("年のキーが進んでいない: %+v", state)
	}

	// 新しい年(2027年)の年間ランキングが始まっている。0時台はぽいんとも集計する回。
	var yc yearRankingCacheDoc
	ysnap, err := yearCacheRef.Get(ctx)
	if err != nil {
		t.Fatalf("年間ランキングのキャッシュが無い: %v", err)
	}
	if err := ysnap.DataTo(&yc); err != nil {
		t.Fatalf("DataTo: %v", err)
	}
	if yc.BattleYearKey != "2027" || yc.PointsYearKey != "2027" {
		t.Errorf("年間の印が 2027 でない: %q / %q", yc.BattleYearKey, yc.PointsYearKey)
	}
	if len(yc.PointsYearTop) != 1 || yc.PointsYearTop[0].Value != 3 {
		t.Errorf("2027年の年間ぽいんとは新しい年のぶんだけ: %+v", yc.PointsYearTop)
	}
	if len(yc.BattleYearTop) != 0 {
		t.Errorf("2027年のせんとうりょくはまだ無い: %+v", yc.BattleYearTop)
	}

	// 次の実行ではもう締めない(称号が増えない)。
	if err := appendPeriodRankings(ctx, client, map[string]interface{}{}, users, users, now.Add(time.Hour)); err != nil {
		t.Fatalf("appendPeriodRankings 2: %v", err)
	}
	if crownCount() != 1 {
		t.Errorf("2回目の実行で称号が増えた: %d", crownCount())
	}

	// 年のキーが 2026 のまま残っていても(締めが rankingCloseRetryGo で済んだ場合)、
	// アーカイブがあるので読み直さずにキーだけ進む。
	if err := savePeriodState(ctx, client, &periodStateDoc{WeekKey: "2026-12-28", MonthKey: "2027-01", YearKey: "2026"}); err != nil {
		t.Fatalf("seed state: %v", err)
	}
	if err := appendPeriodRankings(ctx, client, map[string]interface{}{}, users, users, now.Add(2*time.Hour)); err != nil {
		t.Fatalf("appendPeriodRankings 3: %v", err)
	}
	state, err = loadPeriodState(ctx, client)
	if err != nil {
		t.Fatalf("loadPeriodState: %v", err)
	}
	if state.YearKey != "2027" || crownCount() != 1 {
		t.Errorf("締め済みの年はキーだけ進むべき: %+v crown=%d", state, crownCount())
	}
}

// 年の途中で年間ランキングが入った場合。基準(先月までの合計)を作り、
// 年間 = 基準 + 今月ぶん になる。
func TestAppendPeriodRankings_YearIsBasePlusThisMonth(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	for _, ref := range []*firestore.DocumentRef{
		client.Collection("cache_data").Doc(periodStateDocID),
		client.Collection("cache_data").Doc("ranking_cache" + yearCacheDocSuffix),
		client.Collection("cache_data").Doc(yearBaseDocID),
	} {
		keepDoc(t, ref)
	}
	client.Collection("cache_data").Doc(yearBaseDocID).Delete(ctx)

	// 2014/3/12(水)0:20。週は 3/10〜。
	now := time.Date(2014, 3, 12, 0, 20, 0, 0, jst)
	if err := savePeriodState(ctx, client, &periodStateDoc{WeekKey: "2014-03-10", MonthKey: "2014-03", YearKey: "2014"}); err != nil {
		t.Fatalf("seed state: %v", err)
	}
	prefix := "TestYearBasePlusMonth_"
	id := prefix + "a"
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 100, time.Date(2014, 1, 20, 12, 0, 0, 0, jst))  // 1月(基準)
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 20, time.Date(2014, 3, 5, 12, 0, 0, 0, jst))    // 今月・先週
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 3, time.Date(2014, 3, 11, 12, 0, 0, 0, jst))    // 今月・今週
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 999, time.Date(2013, 12, 31, 23, 0, 0, 0, jst)) // 前年
	seedYearLog(t, client, prefix, battleLogsCollection, "a", 500, time.Date(2014, 2, 2, 12, 0, 0, 0, jst))
	seedYearLog(t, client, prefix, battleLogsCollection, "a", 7, time.Date(2014, 3, 11, 12, 0, 0, 0, jst))
	users := []rankingUpdateUserDoc{{ID: id, DisplayName: "A", ScreenName: "screen" + id}}

	data := map[string]interface{}{}
	if err := appendPeriodRankings(ctx, client, data, users, users, now); err != nil {
		t.Fatalf("appendPeriodRankings: %v", err)
	}
	var yc yearRankingCacheDoc
	snap, err := client.Collection("cache_data").Doc("ranking_cache" + yearCacheDocSuffix).Get(ctx)
	if err != nil {
		t.Fatalf("年間ランキングのキャッシュが無い: %v", err)
	}
	if err := snap.DataTo(&yc); err != nil {
		t.Fatalf("DataTo: %v", err)
	}
	if len(yc.PointsYearRanks) != 1 || yc.PointsYearRanks[0].Value != 123 {
		t.Errorf("年間ぽいんと = 1月(100) + 今月(23) = 123 のはず: %+v", yc.PointsYearRanks)
	}
	if len(yc.BattleYearRanks) != 1 || yc.BattleYearRanks[0].Value != 507 {
		t.Errorf("年間せんとうりょく = 2月(500) + 今月(7) = 507 のはず: %+v", yc.BattleYearRanks)
	}
	// 月間・週間は今までどおり。
	month, _ := data["points_month_ranks"].([]periodRankEntry)
	week, _ := data["points_week_ranks"].([]periodRankEntry)
	if len(month) != 1 || month[0].Value != 23 || len(week) != 1 || week[0].Value != 3 {
		t.Errorf("月間 = 23 / 週間 = 3 のはず: %+v / %+v", month, week)
	}

	// 1時間後(ぽいんとを間引く回): せんとうりょくだけ書き直し、ぽいんとは前回の値が残る。
	if err := appendPeriodRankings(ctx, client, map[string]interface{}{}, users, users, now.Add(time.Hour)); err != nil {
		t.Fatalf("appendPeriodRankings 2: %v", err)
	}
	snap, err = client.Collection("cache_data").Doc("ranking_cache" + yearCacheDocSuffix).Get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	yc = yearRankingCacheDoc{}
	if err := snap.DataTo(&yc); err != nil {
		t.Fatalf("DataTo: %v", err)
	}
	if len(yc.PointsYearRanks) != 1 || yc.PointsYearRanks[0].Value != 123 || len(yc.BattleYearRanks) != 1 || yc.BattleYearRanks[0].Value != 507 {
		t.Errorf("間引いた回で年間が欠けた・二重に足された: %+v / %+v", yc.PointsYearRanks, yc.BattleYearRanks)
	}
}

// 締めの途中(称号を付けた後、アーカイブを書く前)で落ちた状態からのやり直し。
// アーカイブが無いので締め直され、称号は増えない。
func TestClosePeriod_YearRetryAfterCrashBeforeArchive(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	prefix := "TestYearCrashRetry_"
	id := prefix + "a"
	start := time.Date(2013, 1, 1, 0, 0, 0, 0, jst)
	end := start.AddDate(1, 0, 0)
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 10, start.AddDate(0, 1, 0))
	profiles := map[string]rankingProfile{id: {ScreenName: "screen" + id}}
	archiveRef := client.Collection("ranking_archive").Doc("year_2013")
	archiveRef.Delete(ctx)
	t.Cleanup(func() { archiveRef.Delete(context.Background()) })

	// 落ちる前に済んでいた書き込みを再現する(年間順位と称号だけがある)。
	if err := saveYearRanks(ctx, client, "2013", map[string]yearRankResult{id: {PointsRank: 1, PointsValue: 10}}); err != nil {
		t.Fatalf("saveYearRanks: %v", err)
	}
	if err := grantCrown(ctx, client, "year_points_first", "2013", []string{id}); err != nil {
		t.Fatalf("grantCrown: %v", err)
	}

	c := periodClosing{Type: "year", Key: "2013", Start: start, End: end}
	if err := closeOne(ctx, client, c, profiles); err != nil {
		t.Fatalf("closeOne: %v", err)
	}
	if _, err := archiveRef.Get(ctx); err != nil {
		t.Fatalf("アーカイブが無ければ締め直すべき: %v", err)
	}
	s, err := client.Collection("users").Doc(id).Get(ctx)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if v, err := s.DataAt("crowns.year_points_first.count"); err != nil || v.(int64) != 1 {
		t.Errorf("やり直しで称号が増えた・消えた: %v (%v)", v, err)
	}
}

// 元日0時の回。12月の月締めと年の締めが同じ実行で起きる。
func TestAppendPeriodRankings_NewYearClosesMonthAndYear(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	monthRef := client.Collection("ranking_archive").Doc("month_2026-12")
	yearRef := client.Collection("ranking_archive").Doc("year_2026")
	for _, ref := range []*firestore.DocumentRef{
		client.Collection("cache_data").Doc(periodStateDocID),
		client.Collection("cache_data").Doc("ranking_cache" + yearCacheDocSuffix),
		client.Collection("cache_data").Doc(yearBaseDocID),
		monthRef, yearRef,
	} {
		keepDoc(t, ref)
	}
	monthRef.Delete(ctx)
	yearRef.Delete(ctx)

	// 年明け前から動いていた状態: 基準は11月まで入っている。
	if err := savePeriodState(ctx, client, &periodStateDoc{WeekKey: "2026-12-28", MonthKey: "2026-12", YearKey: "2026"}); err != nil {
		t.Fatalf("seed state: %v", err)
	}
	prefix := "TestNewYearBoth_"
	id := prefix + "a"
	if err := saveYearBase(ctx, client, &yearBaseDoc{
		YearKey: "2026", Through: time.Date(2026, 12, 1, 0, 0, 0, 0, jst),
		Battle: map[string]int64{}, Points: map[string]int64{id: 40},
	}); err != nil {
		t.Fatalf("seed base: %v", err)
	}
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 40, time.Date(2026, 5, 5, 12, 0, 0, 0, jst))
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 6, time.Date(2026, 12, 31, 23, 59, 0, 0, jst))
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 2, time.Date(2027, 1, 1, 0, 0, 0, 0, jst)) // 元日0時ちょうどは新しい年
	users := []rankingUpdateUserDoc{{ID: id, DisplayName: "A", ScreenName: "screen" + id}}

	now := time.Date(2027, 1, 1, 0, 0, 30, 0, jst)
	if err := appendPeriodRankings(ctx, client, map[string]interface{}{}, users, users, now); err != nil {
		t.Fatalf("appendPeriodRankings: %v", err)
	}

	var month, year rankingArchiveDoc
	for ref, dst := range map[*firestore.DocumentRef]*rankingArchiveDoc{monthRef: &month, yearRef: &year} {
		snap, err := ref.Get(ctx)
		if err != nil {
			t.Fatalf("%s が締められていない: %v", ref.ID, err)
		}
		if err := snap.DataTo(dst); err != nil {
			t.Fatalf("DataTo: %v", err)
		}
	}
	if len(month.PointsTop) != 1 || month.PointsTop[0].Value != 6 {
		t.Errorf("12月の確定値 = 6 のはず: %+v", month.PointsTop)
	}
	if len(year.PointsTop) != 1 || year.PointsTop[0].Value != 46 {
		t.Errorf("2026年の確定値 = 46 のはず(元日0時のログは入らない): %+v", year.PointsTop)
	}
	state, err := loadPeriodState(ctx, client)
	if err != nil {
		t.Fatalf("loadPeriodState: %v", err)
	}
	if state.MonthKey != "2027-01" || state.YearKey != "2027" {
		t.Errorf("キーが進んでいない: %+v", state)
	}
	// 新しい年の年間は、前の年の基準を引きずらない。
	var yc yearRankingCacheDoc
	snap, err := client.Collection("cache_data").Doc("ranking_cache" + yearCacheDocSuffix).Get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if err := snap.DataTo(&yc); err != nil {
		t.Fatalf("DataTo: %v", err)
	}
	if yc.PointsYearKey != "2027" || len(yc.PointsYearRanks) != 1 || yc.PointsYearRanks[0].Value != 2 {
		t.Errorf("2027年の年間 = 2 のはず: key=%q %+v", yc.PointsYearKey, yc.PointsYearRanks)
	}
}

// 年の締めに失敗したら年のキーを進めない(次の実行でやり直す)。
func TestAppendPeriodRankings_FailedYearCloseKeepsKey(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	yearRef := client.Collection("ranking_archive").Doc("year_2026")
	for _, ref := range []*firestore.DocumentRef{
		client.Collection("cache_data").Doc(periodStateDocID),
		client.Collection("cache_data").Doc("ranking_cache" + yearCacheDocSuffix),
		client.Collection("cache_data").Doc(yearBaseDocID),
		yearRef,
	} {
		keepDoc(t, ref)
	}
	yearRef.Delete(ctx)
	if err := savePeriodState(ctx, client, &periodStateDoc{WeekKey: "2026-12-28", MonthKey: "2027-01", YearKey: "2026"}); err != nil {
		t.Fatalf("seed state: %v", err)
	}

	// 読み取りの時間を使い切った状態を作る。
	orig := yearCloseTimeout
	yearCloseTimeout = time.Nanosecond
	t.Cleanup(func() { yearCloseTimeout = orig })

	now := time.Date(2027, 1, 1, 1, 0, 0, 0, jst)
	if err := appendPeriodRankings(ctx, client, map[string]interface{}{}, nil, nil, now); err != nil {
		t.Fatalf("appendPeriodRankings: %v", err)
	}
	state, err := loadPeriodState(ctx, client)
	if err != nil {
		t.Fatalf("loadPeriodState: %v", err)
	}
	if state.YearKey != "2026" {
		t.Errorf("締めに失敗した年のキーを進めてはいけない: %+v", state)
	}
	if _, err := yearRef.Get(ctx); err == nil {
		t.Error("失敗した締めでアーカイブを作ってはいけない")
	}
}

// 週間・月間も「称号 → アーカイブ」の順。称号だけ付いた状態からやり直しても増えない。
func TestClosePeriod_WeekRetryAfterCrashBeforeArchive(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	prefix := "TestWeekCrashRetry_"
	id := prefix + "a"
	start := time.Date(2012, 3, 5, 0, 0, 0, 0, jst) // 月曜
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 10, start.Add(time.Hour))
	profiles := map[string]rankingProfile{id: {ScreenName: "screen" + id}}
	archiveRef := client.Collection("ranking_archive").Doc("week_2012-03-05")
	archiveRef.Delete(ctx)
	t.Cleanup(func() { archiveRef.Delete(context.Background()) })

	if err := grantCrown(ctx, client, "week_points_first", "2012-03-05", []string{id}); err != nil {
		t.Fatalf("grantCrown: %v", err)
	}
	if err := closePeriod(ctx, client, "week", "2012-03-05", start, start.AddDate(0, 0, 7), profiles); err != nil {
		t.Fatalf("closePeriod: %v", err)
	}
	if _, err := archiveRef.Get(ctx); err != nil {
		t.Fatalf("アーカイブが作られていない: %v", err)
	}
	s, err := client.Collection("users").Doc(id).Get(ctx)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if v, err := s.DataAt("crowns.week_points_first.count"); err != nil || v.(int64) != 1 {
		t.Errorf("やり直しで称号が増えた・消えた: %v (%v)", v, err)
	}
}

// 称号を付けられなかったら、アーカイブを書かずにエラーで戻り、期間のキーも進めない
// (次の実行で締め直す)。
func TestClosePeriod_CrownFailureLeavesNoArchive(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	stateRef := client.Collection("cache_data").Doc(periodStateDocID)
	archiveRef := client.Collection("ranking_archive").Doc("week_2012-06-04")
	for _, ref := range []*firestore.DocumentRef{
		stateRef, archiveRef,
		client.Collection("cache_data").Doc("ranking_cache" + yearCacheDocSuffix),
		client.Collection("cache_data").Doc(yearBaseDocID),
	} {
		keepDoc(t, ref)
	}
	archiveRef.Delete(ctx)

	prefix := "TestCrownFail_"
	id := prefix + "a"
	start := time.Date(2012, 6, 4, 0, 0, 0, 0, jst) // 月曜
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 10, start.Add(time.Hour))
	users := []rankingUpdateUserDoc{{ID: id, DisplayName: "A", ScreenName: "screen" + id}}

	orig := grantCrownFn
	t.Cleanup(func() { grantCrownFn = orig })
	grantCrownFn = func(context.Context, *firestore.Client, string, string, []string) error {
		return errors.New("付与に失敗(テスト)")
	}

	profiles := map[string]rankingProfile{id: {ScreenName: "screen" + id}}
	if err := closePeriod(ctx, client, "week", "2012-06-04", start, start.AddDate(0, 0, 7), profiles); err == nil {
		t.Fatal("称号を付けられなかったらエラーを返すべき")
	}
	if _, err := archiveRef.Get(ctx); err == nil {
		t.Fatal("称号を付けられなかった締めでアーカイブを作ってはいけない")
	}

	// 毎時の更新から見ても、その週のキーは進まない。
	if err := savePeriodState(ctx, client, &periodStateDoc{WeekKey: "2012-06-04", MonthKey: "2012-06", YearKey: "2012"}); err != nil {
		t.Fatalf("seed state: %v", err)
	}
	now := time.Date(2012, 6, 11, 1, 0, 0, 0, jst) // 翌週の月曜
	if err := appendPeriodRankings(ctx, client, map[string]interface{}{}, users, users, now); err != nil {
		t.Fatalf("appendPeriodRankings: %v", err)
	}
	state, err := loadPeriodState(ctx, client)
	if err != nil {
		t.Fatalf("loadPeriodState: %v", err)
	}
	if state.WeekKey != "2012-06-04" {
		t.Errorf("締められなかった週のキーを進めてはいけない: %+v", state)
	}

	// 付与が通るようになれば、次の実行で締まってキーが進む。
	grantCrownFn = orig
	if err := appendPeriodRankings(ctx, client, map[string]interface{}{}, users, users, now.Add(time.Hour)); err != nil {
		t.Fatalf("appendPeriodRankings 2: %v", err)
	}
	if _, err := archiveRef.Get(ctx); err != nil {
		t.Errorf("次の実行で締まるべき: %v", err)
	}
	state, err = loadPeriodState(ctx, client)
	if err != nil {
		t.Fatalf("loadPeriodState: %v", err)
	}
	if state.WeekKey != "2012-06-11" {
		t.Errorf("締まったらキーが進むべき: %+v", state)
	}
}

// 合計の入っていない基準(形の違うドキュメント)は信用せず、作り直す。
func TestLoadYearBase_WithoutTotalsIsRebuilt(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	ref := client.Collection("cache_data").Doc(yearBaseDocID)
	keepDoc(t, ref)
	if _, err := ref.Set(ctx, map[string]interface{}{
		"year_key": "2011", "through": time.Date(2011, 3, 1, 0, 0, 0, 0, jst),
		"points": map[string]interface{}{"x": int64(5)},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	base, err := loadYearBase(ctx, client)
	if err != nil || base != nil {
		t.Fatalf("合計の無い基準は未作成として扱う: %+v %v", base, err)
	}
	prefix := "TestBaseRebuild_"
	seedYearLog(t, client, prefix, "sanpai_logs", "a", 9, time.Date(2011, 2, 2, 12, 0, 0, 0, jst))
	rebuilt, err := advanceYearBase(ctx, client, time.Date(2011, 1, 1, 0, 0, 0, 0, jst), "2011", time.Date(2011, 3, 1, 0, 0, 0, 0, jst))
	if err != nil {
		t.Fatalf("advanceYearBase: %v", err)
	}
	if rebuilt.Points[prefix+"a"] != 9 {
		t.Errorf("年初から作り直されていない: %+v", rebuilt)
	}
}

// トータルと期間ぶんは別々に書くが、同じドキュメントに揃う。
func TestRankingUpdate_TotalAndPeriodsAreMerged(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	// この実行で書き直されないフィールド(ぽいんとを間引いた回の前回値にあたる)が、
	// トータルの書き込みでも期間ぶんの書き込みでも消えないこと。
	cacheRef := client.Collection("cache_data").Doc("ranking_cache")
	if _, err := cacheRef.Set(ctx, map[string]interface{}{"kept_from_previous_run": "yes"}, firestore.MergeAll); err != nil {
		t.Fatalf("seed: %v", err)
	}
	t.Cleanup(func() {
		cacheRef.Update(context.Background(), []firestore.Update{{Path: "kept_from_previous_run", Value: firestore.Delete}})
	})

	if err := runRankingUpdate(ctx, client); err != nil {
		t.Fatalf("runRankingUpdate: %v", err)
	}
	snap, err := cacheRef.Get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if v, _ := snap.DataAt("kept_from_previous_run"); v != "yes" {
		t.Errorf("書き直さないフィールドが消えた: %v", v)
	}
	for _, field := range []string{"ranking", "points_ranking", "latest_update", "battle_week_top", "battle_week_ranks", "battle_month_top", "battle_month_ranks"} {
		if _, err := snap.DataAt(field); err != nil {
			t.Errorf("ranking_cache に %s が無い: %v", field, err)
		}
	}
}
