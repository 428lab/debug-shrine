// 期間ランキングの締め(アーカイブ)と、1位への称号付与。
//
// 週明け・月初(JST 0:00)に期間が変わったとき、閉じた期間の最終結果を
// ranking_archive に保存して二度と変えない。定期実行の最後の値を流用せず、
// 閉じた期間の範囲 [期間開始, 次の期間開始) で獲得ログを集計し直す
// (battle_logs / sanpai_logs)。週・月ごとに1回だけのクエリなので安い。
//
// あわせて各ランキングの1〜3位(同点なら全員)に称号を付ける。称号は過去の
// イベントで事実から再判定できないため、users/{id}.crowns に回数を貯める。
package gofunctions

import (
	"context"
	"errors"
	"log"
	"sort"
	"time"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
)

// archiveTopLimit はアーカイブに表示情報つきで残す件数。
// 全ユーザー分の順位は別に軽量な形(periodRankEntry)で持つ。
const archiveTopLimit = 10

// archiveYearTopLimit は年間のアーカイブに表示情報つきで残す件数。年間は年に
// 1回の大きな区切りなので、今のランキングと同じ上位100件まで名前つきで残す。
const archiveYearTopLimit = 100

// archiveTopLimitFor は期間の種類ごとの、表示情報つきで残す件数(純関数)。
func archiveTopLimitFor(periodType string) int {
	if periodType == "year" {
		return archiveYearTopLimit
	}
	return archiveTopLimit
}

// crownDef はランキング入賞(1〜3位)で得られる称号の定義。
type crownDef struct {
	ID         string
	Label      string
	Icon       string
	Desc       string
	PeriodType string // week / month / year
	Metric     string // battle / points
	Place      int    // 1〜3
}

// crownPlaces は称号を付ける順位の数(1〜3位)。
const crownPlaces = 3

// crownDefs は入賞称号。表示順もこの順(週間→月間→年間、指標ごとに1〜3位)。
// 1位の ID は導入時(1位だけだった頃)のまま。
var crownDefs = []crownDef{
	{"week_battle_first", "週間せんとうりょく王", "fa-trophy", "週間せんとうりょくランキング1位", "week", "battle", 1},
	{"week_battle_second", "週間せんとうりょく2位", "fa-medal", "週間せんとうりょくランキング2位", "week", "battle", 2},
	{"week_battle_third", "週間せんとうりょく3位", "fa-medal", "週間せんとうりょくランキング3位", "week", "battle", 3},
	{"week_points_first", "週間ぽいんと王", "fa-trophy", "週間ぽいんとランキング1位", "week", "points", 1},
	{"week_points_second", "週間ぽいんと2位", "fa-medal", "週間ぽいんとランキング2位", "week", "points", 2},
	{"week_points_third", "週間ぽいんと3位", "fa-medal", "週間ぽいんとランキング3位", "week", "points", 3},
	{"month_battle_first", "月間せんとうりょく王", "fa-award", "月間せんとうりょくランキング1位", "month", "battle", 1},
	{"month_battle_second", "月間せんとうりょく2位", "fa-medal", "月間せんとうりょくランキング2位", "month", "battle", 2},
	{"month_battle_third", "月間せんとうりょく3位", "fa-medal", "月間せんとうりょくランキング3位", "month", "battle", 3},
	{"month_points_first", "月間ぽいんと王", "fa-award", "月間ぽいんとランキング1位", "month", "points", 1},
	{"month_points_second", "月間ぽいんと2位", "fa-medal", "月間ぽいんとランキング2位", "month", "points", 2},
	{"month_points_third", "月間ぽいんと3位", "fa-medal", "月間ぽいんとランキング3位", "month", "points", 3},
	{"year_battle_first", "年間せんとうりょく王", "fa-crown", "年間せんとうりょくランキング1位", "year", "battle", 1},
	{"year_battle_second", "年間せんとうりょく2位", "fa-medal", "年間せんとうりょくランキング2位", "year", "battle", 2},
	{"year_battle_third", "年間せんとうりょく3位", "fa-medal", "年間せんとうりょくランキング3位", "year", "battle", 3},
	{"year_points_first", "年間ぽいんと王", "fa-crown", "年間ぽいんとランキング1位", "year", "points", 1},
	{"year_points_second", "年間ぽいんと2位", "fa-medal", "年間ぽいんとランキング2位", "year", "points", 2},
	{"year_points_third", "年間ぽいんと3位", "fa-medal", "年間ぽいんとランキング3位", "year", "points", 3},
}

func crownIDFor(periodType, metric string, place int) string {
	for _, d := range crownDefs {
		if d.PeriodType == periodType && d.Metric == metric && d.Place == place {
			return d.ID
		}
	}
	return ""
}

// rankingArchiveDoc は ranking_archive/{week|month}_{期間キー} の形状。
type rankingArchiveDoc struct {
	PeriodType string    `firestore:"period_type" json:"period_type"`
	PeriodKey  string    `firestore:"period_key" json:"period_key"`
	StartsAt   time.Time `firestore:"starts_at" json:"-"`
	EndsAt     time.Time `firestore:"ends_at" json:"-"`
	ClosedAt   time.Time `firestore:"closed_at" json:"-"`

	BattleTop   []periodEntry     `firestore:"battle_top" json:"battle_top"`
	BattleRanks []periodRankEntry `firestore:"battle_ranks" json:"-"`
	PointsTop   []periodEntry     `firestore:"points_top" json:"points_top"`
	PointsRanks []periodRankEntry `firestore:"points_ranks" json:"-"`
}

// archiveDocID は期間の保存先ID。期間キーは日付/年月/年なので、IDで新しい順に
// 並べ替えられる(週= week_2026-07-20 / 月= month_2026-07 / 年= year_2026)。
func archiveDocID(periodType, periodKey string) string {
	return periodType + "_" + periodKey
}

// periodClosing は「締めるべき期間」1件分。
type periodClosing struct {
	Type  string // week / month / year
	Key   string // 閉じる期間のキー(旧キー)
	Start time.Time
	End   time.Time
}

// detectClosings は期間キーの変化から「閉じるべき期間」を洗い出す(純関数)。
//
// 終了時刻は現在の期間開始ではなく「閉じる期間の開始+1週/1ヶ月/1年」にする。
// スケジュール関数が数期間止まっていた場合でも、閉じる期間の範囲が伸びない
// ようにするため。
func detectClosings(state *periodStateDoc, weekKey, monthKey, yearKey string) []periodClosing {
	var closings []periodClosing

	if state.WeekKey != "" && state.WeekKey != weekKey {
		if start, err := time.ParseInLocation("2006-01-02", state.WeekKey, jst); err == nil {
			closings = append(closings, periodClosing{
				Type:  "week",
				Key:   state.WeekKey,
				Start: start,
				End:   start.AddDate(0, 0, 7),
			})
		}
	}
	if state.MonthKey != "" && state.MonthKey != monthKey {
		if start, err := time.ParseInLocation("2006-01", state.MonthKey, jst); err == nil {
			closings = append(closings, periodClosing{
				Type:  "month",
				Key:   state.MonthKey,
				Start: start,
				End:   start.AddDate(0, 1, 0),
			})
		}
	}
	if state.YearKey != "" && state.YearKey != yearKey {
		if start, err := time.ParseInLocation("2006", state.YearKey, jst); err == nil {
			closings = append(closings, periodClosing{
				Type:  "year",
				Key:   state.YearKey,
				Start: start,
				End:   start.AddDate(1, 0, 0),
			})
		}
	}
	return closings
}

// closePeriod は閉じた期間の最終結果を確定してアーカイブに保存し、
// 1〜3位へ称号を付ける。値は獲得ログを期間範囲で集計し直して出す。
func closePeriod(
	ctx context.Context,
	client *firestore.Client,
	periodType string,
	periodKey string,
	start, end time.Time,
	profiles map[string]rankingProfile,
) error {
	return closePeriodWithin(ctx, client, 0, periodType, periodKey, start, end, profiles)
}

// closePeriodWithin は closePeriod の本体。readTimeout が正なら、ログの集計
// (読み取り)だけをその時間で打ち切る。
//
// 時間を区切るのは読み取りだけで、書き込み(年間順位・称号・アーカイブ)には
// 掛けない。読み取りの途中で打ち切られた場合は何も書かずに戻る。
func closePeriodWithin(
	ctx context.Context,
	client *firestore.Client,
	readTimeout time.Duration,
	periodType string,
	periodKey string,
	start, end time.Time,
	profiles map[string]rankingProfile,
) error {
	readCtx := ctx
	if readTimeout > 0 {
		var cancel context.CancelFunc
		readCtx, cancel = context.WithTimeout(ctx, readTimeout)
		defer cancel()
	}
	battleTotals, err := aggregateBattlePointsRange(readCtx, client, start, end)
	if err != nil {
		return err
	}
	battleScores := pointScores(battleTotals, profiles)

	pointTotals, err := aggregateSanpaiPointsRange(readCtx, client, start, end)
	if err != nil {
		return err
	}
	pointsScores := pointScores(pointTotals, profiles)

	battleTop, battleRanks := buildPeriodRanking(battleScores)
	pointsTop, pointsRanks := buildPeriodRanking(pointsScores)

	// 年間は全員ぶんの順位を本人の記録にも残す(プロフィールの年間の記録用)。
	// 値の上書きなのでやり直しても同じ結果になり、ここで失敗したらアーカイブを
	// 作らずに戻って、次の実行で締めごとやり直せる。
	if periodType == "year" {
		if err := saveYearRanks(ctx, client, periodKey, yearRankResults(battleScores, pointsScores)); err != nil {
			return err
		}
	}

	doc := rankingArchiveDoc{
		PeriodType:  periodType,
		PeriodKey:   periodKey,
		StartsAt:    start,
		EndsAt:      end,
		ClosedAt:    time.Now(),
		BattleTop:   capEntries(battleTop, archiveTopLimitFor(periodType)),
		BattleRanks: battleRanks,
		PointsTop:   capEntries(pointsTop, archiveTopLimitFor(periodType)),
		PointsRanks: pointsRanks,
	}
	// 1〜3位へ称号を付与。ランキングが空(誰も伸びなかった等)なら誰にも付けない。
	//
	// アーカイブより先に付ける。アーカイブの存在を「締めが最後まで終わった」印に
	// するため(年の締めは、アーカイブがあれば締め済みとして読み直さない。closeOne)。
	// 付与は同じ期間について冪等なので、この後で落ちてやり直しても回数は増えない。
	// 付けられなかった人が居たらアーカイブを書かずに戻る(次の実行で締め直す)。
	if err := errors.Join(
		grantCrowns(ctx, client, periodType, "battle", periodKey, battleScores),
		grantCrowns(ctx, client, periodType, "points", periodKey, pointsScores),
	); err != nil {
		return err
	}

	if _, err := client.Collection("ranking_archive").Doc(archiveDocID(periodType, periodKey)).Set(ctx, doc); err != nil {
		return err
	}
	return nil
}

// capEntries は上位N件に切り詰める(純関数)。
func capEntries(entries []periodEntry, limit int) []periodEntry {
	if len(entries) > limit {
		return entries[:limit]
	}
	return entries
}

// placeIDs は1〜3位のユーザーIDを順位ごとに返す(純関数)。
// 順位はランキング表示と同じく同点は同じ順位で、次の順位は人数ぶん飛ぶ
// (30, 30, 20 なら 1位が2人、20 は3位。2位は居ない)。0以下の値は順位に入れない
// (伸び幅0しか居ない期間は誰も入賞しない)。
func placeIDs(scores []periodScore) map[int][]string {
	values := make([]int64, 0, len(scores))
	for _, s := range scores {
		values = append(values, s.Value)
	}
	sort.Slice(values, func(i, j int) bool { return values[i] > values[j] })
	places := map[int][]string{}
	for _, s := range scores {
		if s.Value <= 0 {
			continue
		}
		// 自分より大きい値の数 + 1 が順位
		v := s.Value
		place := sort.Search(len(values), func(i int) bool { return values[i] <= v }) + 1
		if place <= crownPlaces {
			places[place] = append(places[place], s.ID)
		}
	}
	return places
}

// grantCrowns は1〜3位にそれぞれの称号を1つ加算する。1人失敗しても残りの人には
// 付け、失敗をまとめて返す(呼び出し側はアーカイブを書かずに戻り、次の実行で
// 締め直す。既に付いた人は冪等なので増えない)。
func grantCrowns(ctx context.Context, client *firestore.Client, periodType, metric, periodKey string, scores []periodScore) error {
	var errs []error
	for place, ids := range placeIDs(scores) {
		errs = append(errs, grantCrownFn(ctx, client, crownIDFor(periodType, metric, place), periodKey, ids))
	}
	return errors.Join(errs...)
}

// grantCrownFn は称号の付与。テストで失敗を起こすために差し替える。
var grantCrownFn = grantCrown

// grantCrown は1つの称号を ids の全員に1回ぶん加算する。
//
// 同じ期間のぶんを二重に足さない。締めは「称号を付与 → アーカイブを保存」の順で、
// 途中で関数が落ちると期間のキーが進まず、次の実行で同じ期間をもう一度締める。
// そのとき既に付けた人へもう1回足してしまわないよう、最後に付けた期間
// (latest_period)が今回と同じなら何もしない。
func grantCrown(ctx context.Context, client *firestore.Client, crownID, periodKey string, ids []string) error {
	if crownID == "" {
		return nil
	}
	var errs []error
	for _, id := range ids {
		ref := client.Collection("users").Doc(id)
		err := client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
			snap, err := tx.Get(ref)
			if err != nil && grpcstatus.Code(err) != codes.NotFound {
				return err
			}
			if err == nil {
				if v, err := snap.DataAt("crowns." + crownID + ".latest_period"); err == nil {
					if latest, _ := v.(string); latest == periodKey {
						return nil
					}
				}
			}
			return tx.Set(ref, map[string]interface{}{
				"crowns": map[string]interface{}{
					crownID: map[string]interface{}{
						"count":         firestore.Increment(1),
						"latest_period": periodKey,
					},
				},
			}, firestore.MergeAll)
		})
		if err != nil {
			log.Printf("rankingArchive: grant crown %s to %s failed: %v", crownID, id, err)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
