package gofunctions

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestRanking_CacheHeaders(t *testing.T) {
	// screen_name 無し(全員共通のグローバル応答)は共有キャッシュ可能にする。
	globalRec := httptest.NewRecorder()
	setRankingCacheHeaders(globalRec, "")
	got := globalRec.Header().Get("Cache-Control")
	want := "public, max-age=60, s-maxage=300, stale-while-revalidate=600"
	if got != want {
		t.Errorf("global Cache-Control = %q, want %q", got, want)
	}

	// screen_name 付き(my_rank を含む個人化応答)は共有キャッシュに載せない。
	// 他人に別人の順位が返る事故を防ぐため no-store であることを保証する。
	personalRec := httptest.NewRecorder()
	setRankingCacheHeaders(personalRec, "user50")
	got = personalRec.Header().Get("Cache-Control")
	want = "private, no-store"
	if got != want {
		t.Errorf("personalized Cache-Control = %q, want %q", got, want)
	}
}

func TestRanking_TopListAndMyRank(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	entries := []map[string]interface{}{}
	for i := 1; i <= 120; i++ {
		n := strconv.Itoa(i)
		entries = append(entries, map[string]interface{}{
			"display_name": "user" + n,
			"screen_name":  "user" + n,
			"image_path":   "https://example.com/" + n + ".png",
			"battle_point": int64(1000 - i),
			"rank":         int64(i),
		})
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 123000000, time.UTC)
	docID := "ranking_cache_TestRanking_TopListAndMyRank"
	if _, err := client.Collection("cache_data").Doc(docID).Set(ctx, map[string]interface{}{
		"ranking":       entries,
		"latest_update": now,
	}); err != nil {
		t.Fatalf("failed to seed ranking cache: %v", err)
	}

	out, err := buildRankingResponseFromDoc(ctx, client, docID, "user50", time.Now())
	if err != nil {
		t.Fatalf("buildRankingResponseFromDoc: %v", err)
	}
	if len(out.Ranking) != 100 {
		t.Errorf("ranking length = %d, want 100", len(out.Ranking))
	}
	if out.Ranking[0].ScreenName != "user1" {
		t.Errorf("ranking[0].screen_name = %q, want user1", out.Ranking[0].ScreenName)
	}
	if out.MyRank == nil || out.MyRank.ScreenName != "user50" {
		t.Fatalf("my_rank = %+v, want screen_name user50", out.MyRank)
	}
	if out.LatestUpdate == nil || out.LatestUpdate.Seconds != now.Unix() {
		t.Errorf("latest_update = %+v, want seconds=%d", out.LatestUpdate, now.Unix())
	}
}

func TestRanking_NoScreenNameOmitsMyRank(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	docID := "ranking_cache_TestRanking_NoScreenNameOmitsMyRank"
	if _, err := client.Collection("cache_data").Doc(docID).Set(ctx, map[string]interface{}{
		"ranking": []map[string]interface{}{
			{"display_name": "a", "screen_name": "a", "image_path": "", "battle_point": int64(1), "rank": int64(1)},
		},
		"latest_update": time.Now(),
	}); err != nil {
		t.Fatalf("failed to seed ranking cache: %v", err)
	}

	out, err := buildRankingResponseFromDoc(ctx, client, docID, "", time.Now())
	if err != nil {
		t.Fatalf("buildRankingResponseFromDoc: %v", err)
	}
	if out.MyRank != nil {
		t.Errorf("my_rank should be nil when screen_name is not given, got: %+v", out.MyRank)
	}
}

func TestRanking_MissingRankingFieldIsError(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	docID := "ranking_cache_TestRanking_MissingRankingFieldIsError"
	if _, err := client.Collection("cache_data").Doc(docID).Set(ctx, map[string]interface{}{
		"latest_update": time.Now(),
	}); err != nil {
		t.Fatalf("failed to seed ranking cache: %v", err)
	}

	if _, err := buildRankingResponseFromDoc(ctx, client, docID, "", time.Now()); err == nil {
		t.Fatal("expected an error when ranking field is missing, got nil")
	}
}

func TestRanking_ResponseJSONFieldNames(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	docID := "ranking_cache_TestRanking_ResponseJSONFieldNames"
	now := time.Date(2026, 2, 2, 3, 4, 5, 600000000, time.UTC)
	if _, err := client.Collection("cache_data").Doc(docID).Set(ctx, map[string]interface{}{
		"ranking": []map[string]interface{}{
			{"display_name": "a", "screen_name": "a", "image_path": "", "battle_point": int64(1), "rank": int64(1)},
		},
		"latest_update": now,
	}); err != nil {
		t.Fatalf("failed to seed ranking cache: %v", err)
	}

	out, err := buildRankingResponseFromDoc(ctx, client, docID, "a", time.Now())
	if err != nil {
		t.Fatalf("buildRankingResponseFromDoc: %v", err)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var asMap map[string]interface{}
	if err := json.Unmarshal(raw, &asMap); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	latestUpdate, ok := asMap["latest_update"].(map[string]interface{})
	if !ok {
		t.Fatalf("latest_update is not an object: %v", asMap["latest_update"])
	}
	if _, ok := latestUpdate["_seconds"]; !ok {
		t.Errorf("latest_update JSON is missing _seconds key: %v", latestUpdate)
	}
	if _, ok := latestUpdate["_nanoseconds"]; !ok {
		t.Errorf("latest_update JSON is missing _nanoseconds key: %v", latestUpdate)
	}
	myRank, ok := asMap["my_rank"].(map[string]interface{})
	if !ok {
		t.Fatalf("my_rank is not an object: %v", asMap["my_rank"])
	}
	if myRank["screen_name"] != "a" {
		t.Errorf("my_rank.screen_name = %v, want a", myRank["screen_name"])
	}
}

func TestRanking_PointsRankingTopAndMyPointRank(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	battleEntries := []map[string]interface{}{
		{"display_name": "a", "screen_name": "a", "image_path": "", "battle_point": int64(1), "rank": int64(1)},
	}
	pointsEntries := []map[string]interface{}{}
	for i := 1; i <= 120; i++ {
		n := strconv.Itoa(i)
		pointsEntries = append(pointsEntries, map[string]interface{}{
			"display_name": "puser" + n,
			"screen_name":  "puser" + n,
			"image_path":   "https://example.com/" + n + ".png",
			"point":        int64(2000 - i),
			"rank":         int64(i),
		})
	}
	docID := "ranking_cache_TestRanking_PointsRankingTopAndMyPointRank"
	if _, err := client.Collection("cache_data").Doc(docID).Set(ctx, map[string]interface{}{
		"ranking":        battleEntries,
		"points_ranking": pointsEntries,
		"latest_update":  time.Now(),
	}); err != nil {
		t.Fatalf("failed to seed ranking cache: %v", err)
	}

	out, err := buildRankingResponseFromDoc(ctx, client, docID, "puser110", time.Now())
	if err != nil {
		t.Fatalf("buildRankingResponseFromDoc: %v", err)
	}
	if len(out.PointsRanking) != 100 {
		t.Errorf("points_ranking length = %d, want 100", len(out.PointsRanking))
	}
	if out.PointsRanking[0].ScreenName != "puser1" {
		t.Errorf("points_ranking[0].screen_name = %q, want puser1", out.PointsRanking[0].ScreenName)
	}
	// my_point_rank はトップ100の外(110位)でも全件走査で見つかるべき。
	if out.MyPointRank == nil || out.MyPointRank.ScreenName != "puser110" {
		t.Fatalf("my_point_rank = %+v, want screen_name puser110", out.MyPointRank)
	}
	if out.MyPointRank.Point != 1890 {
		t.Errorf("my_point_rank.point = %d, want 1890", out.MyPointRank.Point)
	}
	// 戦闘力側の my_rank には puser110 は存在しないので nil のはず。
	if out.MyRank != nil {
		t.Errorf("my_rank should be nil for points-only user, got: %+v", out.MyRank)
	}

	// JSONフィールド名の検証(point / my_point_rank)。
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var asMap map[string]interface{}
	if err := json.Unmarshal(raw, &asMap); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	pointsRanking, ok := asMap["points_ranking"].([]interface{})
	if !ok || len(pointsRanking) == 0 {
		t.Fatalf("points_ranking is not a non-empty array: %v", asMap["points_ranking"])
	}
	first, ok := pointsRanking[0].(map[string]interface{})
	if !ok {
		t.Fatalf("points_ranking[0] is not an object: %v", pointsRanking[0])
	}
	if _, ok := first["point"]; !ok {
		t.Errorf("points_ranking[0] JSON is missing point key: %v", first)
	}
	myPointRank, ok := asMap["my_point_rank"].(map[string]interface{})
	if !ok {
		t.Fatalf("my_point_rank is not an object: %v", asMap["my_point_rank"])
	}
	if myPointRank["screen_name"] != "puser110" {
		t.Errorf("my_point_rank.screen_name = %v, want puser110", myPointRank["screen_name"])
	}
}

func TestRanking_MissingPointsRankingIsEmptyNotError(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	// points_ranking は後付けフィールド。新rankingUpdateGoが走る前の旧キャッシュ
	// ドキュメントには存在しないが、エラーにせず空配列で返すべき。
	docID := "ranking_cache_TestRanking_MissingPointsRanking"
	if _, err := client.Collection("cache_data").Doc(docID).Set(ctx, map[string]interface{}{
		"ranking": []map[string]interface{}{
			{"display_name": "a", "screen_name": "a", "image_path": "", "battle_point": int64(1), "rank": int64(1)},
		},
		"latest_update": time.Now(),
	}); err != nil {
		t.Fatalf("failed to seed ranking cache: %v", err)
	}

	out, err := buildRankingResponseFromDoc(ctx, client, docID, "a", time.Now())
	if err != nil {
		t.Fatalf("buildRankingResponseFromDoc should not error on missing points_ranking: %v", err)
	}
	if out.PointsRanking == nil || len(out.PointsRanking) != 0 {
		t.Errorf("points_ranking should be an empty slice, got: %+v", out.PointsRanking)
	}
	if out.MyPointRank != nil {
		t.Errorf("my_point_rank should be nil when points_ranking is missing, got: %+v", out.MyPointRank)
	}
	// JSONでも null ではなく [] になるべき。
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var asMap map[string]interface{}
	if err := json.Unmarshal(raw, &asMap); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if arr, ok := asMap["points_ranking"].([]interface{}); !ok || len(arr) != 0 {
		t.Errorf("points_ranking JSON should be an empty array, got: %v", asMap["points_ranking"])
	}
}

func TestRanking_ScreenNameNotFound(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	docID := "ranking_cache_TestRanking_ScreenNameNotFound"
	if _, err := client.Collection("cache_data").Doc(docID).Set(ctx, map[string]interface{}{
		"ranking": []map[string]interface{}{
			{"display_name": "a", "screen_name": "a", "image_path": "", "battle_point": int64(1), "rank": int64(1)},
		},
		"latest_update": time.Now(),
	}); err != nil {
		t.Fatalf("failed to seed ranking cache: %v", err)
	}

	out, err := buildRankingResponseFromDoc(ctx, client, docID, "not-in-ranking", time.Now())
	if err != nil {
		t.Fatalf("buildRankingResponseFromDoc: %v", err)
	}
	if out.MyRank != nil {
		t.Errorf("my_rank should be nil when screen_name is not found in ranking, got: %+v", out.MyRank)
	}
}

func TestRanking_PeriodsInResponse(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	// 上位は表示情報つき(*_top)、順位照会は全ユーザー分(*_ranks)。
	// 圏外のユーザーでも my_rank が引けることを確認する。
	docID := "ranking_cache_TestRanking_PeriodsInResponse"
	if _, err := client.Collection("cache_data").Doc(docID).Set(ctx, map[string]interface{}{
		"ranking": []map[string]interface{}{
			{"display_name": "a", "screen_name": "a", "image_path": "", "battle_point": int64(1), "rank": int64(1)},
		},
		"points_ranking": []map[string]interface{}{},
		"battle_week_top": []map[string]interface{}{
			{"display_name": "王者", "screen_name": "winner", "image_path": "https://example.com/w.png", "value": int64(500), "rank": int64(1)},
		},
		"battle_week_ranks": []map[string]interface{}{
			{"screen_name": "winner", "value": int64(500), "rank": int64(1)},
			{"screen_name": "outsider", "value": int64(3), "rank": int64(120)},
		},
		"points_month_top": []map[string]interface{}{
			{"display_name": "b", "screen_name": "b", "image_path": "", "value": int64(42), "rank": int64(1)},
		},
		"points_month_ranks": []map[string]interface{}{
			{"screen_name": "b", "value": int64(42), "rank": int64(1)},
		},
		"latest_update": time.Now(),
	}); err != nil {
		t.Fatalf("failed to seed ranking cache: %v", err)
	}

	out, err := buildRankingResponseFromDoc(ctx, client, docID, "outsider", time.Now())
	if err != nil {
		t.Fatalf("buildRankingResponseFromDoc: %v", err)
	}

	week, ok := out.Periods["battle_week"]
	if !ok {
		t.Fatalf("periods に battle_week が無い: %+v", out.Periods)
	}
	if len(week.Ranking) != 1 || week.Ranking[0].ScreenName != "winner" || week.Ranking[0].Value != 500 {
		t.Errorf("battle_week の上位が違う: %+v", week.Ranking)
	}
	if week.MyRank == nil || week.MyRank.Rank != 120 || week.MyRank.Value != 3 {
		t.Fatalf("圏外(120位)でも my_rank が引けるべき: %+v", week.MyRank)
	}

	month, ok := out.Periods["points_month"]
	if !ok || len(month.Ranking) != 1 || month.Ranking[0].Value != 42 {
		t.Errorf("points_month が違う: %+v", month)
	}
	if month.MyRank != nil {
		t.Errorf("ランキングに居ないユーザーの my_rank は nil であるべき: %+v", month.MyRank)
	}

	// 未集計の期間はエラーにせず空配列(フロントがトータルへフォールバックする)。
	empty, ok := out.Periods["battle_month"]
	if !ok {
		t.Fatalf("periods に battle_month が無い")
	}
	if empty.Ranking == nil || len(empty.Ranking) != 0 {
		t.Errorf("未集計の期間は空配列であるべき: %+v", empty.Ranking)
	}

	// JSONでも periods が null ではなくオブジェクト、空配列は [] になること。
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var asMap map[string]interface{}
	if err := json.Unmarshal(raw, &asMap); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	periods, ok := asMap["periods"].(map[string]interface{})
	if !ok || len(periods) != 6 {
		t.Fatalf("periods は6キー(指標2 × 週間・月間・年間)のオブジェクトであるべき: %v", asMap["periods"])
	}
	// 年間のドキュメントが無くても、年間は空配列で返る(エラーにしない)。
	by, ok := periods["battle_year"].(map[string]interface{})
	if !ok {
		t.Fatalf("battle_year がオブジェクトでない: %v", periods["battle_year"])
	}
	if arr, ok := by["ranking"].([]interface{}); !ok || len(arr) != 0 {
		t.Errorf("年間が未作成なら ranking は [] であるべき: %v", by["ranking"])
	}
	bm, ok := periods["battle_month"].(map[string]interface{})
	if !ok {
		t.Fatalf("battle_month がオブジェクトでない: %v", periods["battle_month"])
	}
	if arr, ok := bm["ranking"].([]interface{}); !ok || len(arr) != 0 {
		t.Errorf("未集計期間の ranking は [] であるべき: %v", bm["ranking"])
	}
	if _, exists := bm["my_rank"]; exists {
		t.Errorf("該当なしの my_rank はキーごと省略されるべき: %v", bm)
	}
}

func TestRankingUpdate_WritesPeriodRankings(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	// 獲得ログが無い状態では、せんとうりょくの期間ランキングは空。
	// 期間状態(締めの検出用)は書かれる。
	if err := runRankingUpdate(ctx, client); err != nil {
		t.Fatalf("runRankingUpdate: %v", err)
	}
	stateSnap, err := client.Collection("cache_data").Doc(periodStateDocID).Get(ctx)
	if err != nil {
		t.Fatalf("期間状態ドキュメントが作られていない: %v", err)
	}
	var state periodStateDoc
	if err := stateSnap.DataTo(&state); err != nil {
		t.Fatalf("DataTo: %v", err)
	}
	if state.WeekKey == "" || state.MonthKey == "" || state.YearKey == "" {
		t.Errorf("期間状態にキーが入るべき: %+v", state)
	}

	snap, err := client.Collection("cache_data").Doc("ranking_cache").Get(ctx)
	if err != nil {
		t.Fatalf("failed to read ranking_cache: %v", err)
	}
	var out rankingCacheDoc
	if err := snap.DataTo(&out); err != nil {
		t.Fatalf("DataTo: %v", err)
	}
	if len(out.BattleWeekTop) != 0 {
		t.Errorf("獲得ログが無ければ週間せんとうりょくは空であるべき: %+v", out.BattleWeekTop)
	}
	if out.Ranking == nil {
		t.Error("トータルのランキングは従来どおり書かれるべき")
	}
}
