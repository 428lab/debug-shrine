// 年間ランキング(暦年・JST)。
//
// 週間・月間(ranking_period.go)と同じく「参拝1回で得た量」のログの合計だが、
// 1年ぶんのログを毎時読み直すと、年末には読み取りが週間・月間の十数倍になる。
// そこで「締め済みの月までの合計(基準)」を cache_data/ranking_year_base に
// 持ち、毎時の値は 基準 + 今月ぶん(月間ランキングのために既に集計している)
// で出す。追加の読み取りは、月が変わったときに閉じた月を基準へ足す1回だけ。
//
// 年の確定値(締め)は基準を使わず、週間・月間と同じく閉じた年の範囲
// [1/1, 翌年1/1) でログを集計し直す(closePeriod)。基準はあくまで途中経過用。
package gofunctions

import (
	"context"
	"encoding/json"
	"log"
	"strconv"
	"time"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
)

// yearRankingFirstYear は年間ランキングが扱う最初の年。これより前の年は締めない。
// 導入が2026年の暮れで、年が明けてから本番に出ても2026年を締められるように
// 「初回の実行で前年のアーカイブが無ければ締める」処理を入れてある
// (firstRunYearClosing)。その処理が2025年以前まで遡らないための下限。
const yearRankingFirstYear = 2026

// battleLogsEpoch はせんとうりょくの獲得ログ(battle_logs)が存在する最初の時刻。
// ログ方式への切り替えと遡り作成(battle_logs_backfill.go / ranking_close_july.go)
// で作れたのは2026年7月以降のぶんだけなので、これをまたぐ期間(=2026年の年間)の
// せんとうりょくは「7月以降の集計」になる。画面に注記を出すために持つ。
var battleLogsEpoch = time.Date(2026, 7, 1, 0, 0, 0, 0, jst)

// yearBaseDocID は年間ランキングの基準(締め済みの月までの合計)の置き場所。
const yearBaseDocID = "ranking_year_base"

// yearCacheDocSuffix は年間ランキングのキャッシュのドキュメントIDの接尾辞
// (cache_data/ranking_cache_year)。全ユーザー分の順位リストが週間・月間より
// 大きくなるので、ranking_cache(1MiB上限に近い)とは別のドキュメントにする。
const yearCacheDocSuffix = "_year"

// yearCloseTimeout は年の締めでログの読み取りに使ってよい時間。1年ぶんのログを
// 読むので、万一終わらなくてもランキング本体の更新(rankingUpdateGo。全体で
// 300秒)を巻き添えにしないよう、ここで切り上げる。切り上げた年はキーを進めない
// ので次の実行でやり直す。どうしても終わらない場合は rankingCloseRetryGo
// (540秒)を手でキックする(closeOne)。
var yearCloseTimeout = 180 * time.Second // テストで差し替えるので var

// yearBaseTimeout は基準の作り直し・追いつきに使ってよい時間。
const yearBaseTimeout = 120 * time.Second

// yearBounds は現在時刻から暦年(JST)の開始時刻とキー("2026")を求める(純関数)。
func yearBounds(now time.Time) (yearStart time.Time, yearKey string) {
	t := now.In(jst)
	yearStart = time.Date(t.Year(), 1, 1, 0, 0, 0, 0, jst)
	return yearStart, strconv.Itoa(t.Year())
}

// yearBaseDoc は cache_data/ranking_year_base の形状。
// Battle / Points は github_id → [年初, Through) の合計。
//
// 保存するときは Battle / Points を JSON にまとめて1つのバイト列(totals)にする
// (yearBaseStored)。github_id をキーにした map のまま置くと、キー1つごとに
// 単一フィールドインデックスが張られ、人数が増えると1ドキュメントあたりの
// インデックス件数の上限(4万件)に当たる。この値で検索することは無い。
type yearBaseDoc struct {
	YearKey string
	Through time.Time
	Battle  map[string]int64
	Points  map[string]int64
}

// yearBaseStored は yearBaseDoc の Firestore 上の形。
type yearBaseStored struct {
	YearKey string    `firestore:"year_key"`
	Through time.Time `firestore:"through"`
	Totals  []byte    `firestore:"totals"`
}

type yearBaseTotals struct {
	Battle map[string]int64 `json:"battle"`
	Points map[string]int64 `json:"points"`
}

func saveYearBase(ctx context.Context, client *firestore.Client, base *yearBaseDoc) error {
	totals, err := json.Marshal(yearBaseTotals{Battle: base.Battle, Points: base.Points})
	if err != nil {
		return err
	}
	_, err = client.Collection("cache_data").Doc(yearBaseDocID).Set(ctx, yearBaseStored{
		YearKey: base.YearKey, Through: base.Through, Totals: totals,
	})
	return err
}

// yearBaseCatchUp は基準をどこから足せば今月の頭まで追いつくかを返す(純関数)。
//
//   - reset: 基準が無い・別の年のもの・範囲がおかしい → 年初から作り直す
//   - from:  ここから monthStart の手前までのログを基準へ足す
//   - need:  足すものがある(from < monthStart)。1月は年初=月初なので false
func yearBaseCatchUp(base *yearBaseDoc, yearStart time.Time, yearKey string, monthStart time.Time) (from time.Time, reset, need bool) {
	if base == nil || base.YearKey != yearKey || base.Through.Before(yearStart) || base.Through.After(monthStart) {
		return yearStart, true, yearStart.Before(monthStart)
	}
	return base.Through, false, base.Through.Before(monthStart)
}

// loadYearBase は基準を読む。未作成なら nil。
func loadYearBase(ctx context.Context, client *firestore.Client) (*yearBaseDoc, error) {
	snap, err := client.Collection("cache_data").Doc(yearBaseDocID).Get(ctx)
	if err != nil {
		if grpcstatus.Code(err) == codes.NotFound {
			return nil, nil
		}
		return nil, err
	}
	var stored yearBaseStored
	if err := snap.DataTo(&stored); err != nil {
		return nil, err
	}
	// 合計が入っていない基準は信用しない(未作成として作り直させる)。
	// saveYearBase は必ず中身のある JSON を書くので、正常な基準はここに来ない。
	if len(stored.Totals) == 0 {
		return nil, nil
	}
	var totals yearBaseTotals
	if err := json.Unmarshal(stored.Totals, &totals); err != nil {
		return nil, err
	}
	return &yearBaseDoc{YearKey: stored.YearKey, Through: stored.Through, Battle: totals.Battle, Points: totals.Points}, nil
}

// advanceYearBase は基準を今月の頭まで追いつかせて返す。
//
// 月が変わった最初の実行で、閉じた月のログを1回だけ読んで基準へ足す。関数が
// 数か月止まっていても、基準の Through から今月の頭までをまとめて読むので追いつく。
// 年が変わったら空から作り直す。書き込みは1ドキュメントの上書きなので、途中で
// 落ちても「足す前」か「足した後」のどちらかになり、二重に足されることはない。
func advanceYearBase(ctx context.Context, client *firestore.Client, yearStart time.Time, yearKey string, monthStart time.Time) (*yearBaseDoc, error) {
	base, err := loadYearBase(ctx, client)
	if err != nil {
		return nil, err
	}
	from, reset, need := yearBaseCatchUp(base, yearStart, yearKey, monthStart)
	if !reset && !need {
		return base, nil
	}
	if reset {
		base = &yearBaseDoc{YearKey: yearKey}
	}
	if base.Battle == nil {
		base.Battle = map[string]int64{}
	}
	if base.Points == nil {
		base.Points = map[string]int64{}
	}
	if need {
		cctx, cancel := context.WithTimeout(ctx, yearBaseTimeout)
		defer cancel()
		battle, err := aggregateBattlePointsRange(cctx, client, from, monthStart)
		if err != nil {
			return nil, err
		}
		points, err := aggregateSanpaiPointsRange(cctx, client, from, monthStart)
		if err != nil {
			return nil, err
		}
		for id, v := range battle {
			base.Battle[id] += v
		}
		for id, v := range points {
			base.Points[id] += v
		}
		log.Printf("rankingUpdate: 年間の基準を %s 〜 %s のぶん進めた(%s年)",
			from.Format("2006-01-02"), monthStart.Format("2006-01-02"), yearKey)
	}
	base.Through = monthStart
	if err := saveYearBase(ctx, client, base); err != nil {
		return nil, err
	}
	return base, nil
}

// yearTotals は 基準(年初〜今月の頭)+ 今月ぶん を足した年間の合計を返す(純関数)。
func yearTotals(base, month map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(base)+len(month))
	for id, v := range base {
		out[id] += v
	}
	for id, v := range month {
		out[id] += v
	}
	return out
}

// yearRankingCacheDoc は cache_data/ranking_cache_year の形状。
//
// *_year_key はその指標の値がどの年のものかの印。年が変わった直後は、新しい年の
// 値が書かれるまで前の年の値が残っている(ぽいんとは3時間ごとの間引きもある)。
// 配信側(rankingGo)は印が今の年と違う指標を空として扱い、前の年の順位を
// 「今年の年間」として見せない。
type yearRankingCacheDoc struct {
	BattleYearKey   string            `firestore:"battle_year_key"`
	BattleYearTop   []periodEntry     `firestore:"battle_year_top"`
	BattleYearRanks []periodRankEntry `firestore:"battle_year_ranks"`
	PointsYearKey   string            `firestore:"points_year_key"`
	PointsYearTop   []periodEntry     `firestore:"points_year_top"`
	PointsYearRanks []periodRankEntry `firestore:"points_year_ranks"`
}

// putYearRanking は年間ランキング1指標ぶんをキャッシュ用のマップに詰める。
// metric は "battle" / "points"。
func putYearRanking(data map[string]interface{}, metric, yearKey string, scores []periodScore) {
	putPeriodRanking(data, metric+"_year", scores)
	data[metric+"_year_key"] = yearKey
}

// firstRunYearClosing は、年間ランキングを入れてから最初の実行(状態に年のキーが
// まだ無い)で「前の年」を締めるべきかを返す。締めるなら periodClosing、締めない
// なら nil。
//
// 年の締めは「状態のキーが変わった」ことで検出するので、年が明けた後に導入すると
// 前の年(導入した年)は検出されず、締められないまま過ぎてしまう。そこで初回だけ、
// 前の年のアーカイブが無ければ締める。yearRankingFirstYear より前の年は対象外。
func firstRunYearClosing(ctx context.Context, client *firestore.Client, state *periodStateDoc, yearStart time.Time) (*periodClosing, error) {
	if state.YearKey != "" {
		return nil, nil
	}
	prevStart := yearStart.AddDate(-1, 0, 0)
	if prevStart.Year() < yearRankingFirstYear {
		return nil, nil
	}
	prevKey := strconv.Itoa(prevStart.Year())
	exists, err := archiveExists(ctx, client, "year", prevKey)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, nil
	}
	return &periodClosing{Type: "year", Key: prevKey, Start: prevStart, End: yearStart}, nil
}

// yearRankResult は1人の年間順位(users/{id}.year_ranks.{年} に残す形)。
// 入賞称号(1〜3位)とは別に、全員ぶんの「その年は何位だったか」を残して
// プロフィールの年間の記録に出す。アーカイブは screen_name で順位を持つので
// 名前を変えると引けなくなるが、こちらは github_id にひも付くので変わらない。
// 順位が 0 の指標は「その年その指標では圏外(伸びが無かった)」。
type yearRankResult struct {
	BattleRank  int64 `firestore:"battle_rank"`
	BattleValue int64 `firestore:"battle_value"`
	PointsRank  int64 `firestore:"points_rank"`
	PointsValue int64 `firestore:"points_value"`
}

// yearRankResults は2つの指標のスコア列から、github_id ごとの年間順位を作る(純関数)。
// 順位はランキング表示と同じ数え方(同点は同じ順位)。
func yearRankResults(battle, points []periodScore) map[string]yearRankResult {
	out := map[string]yearRankResult{}
	for id, r := range competitionRanksByID(battle) {
		res := out[id]
		res.BattleRank, res.BattleValue = r.Rank, r.Value
		out[id] = res
	}
	for id, r := range competitionRanksByID(points) {
		res := out[id]
		res.PointsRank, res.PointsValue = r.Rank, r.Value
		out[id] = res
	}
	return out
}

type idRank struct {
	Rank  int64
	Value int64
}

// competitionRanksByID はスコア列の順位を github_id ごとに返す(純関数)。
// 数え方は buildPeriodRanking と同じ(値の降順、同点は同じ順位で次は人数ぶん飛ぶ)。
func competitionRanksByID(scores []periodScore) map[string]idRank {
	sorted := sortedPeriodScores(scores)
	out := make(map[string]idRank, len(sorted))
	rank := int64(1)
	for i, s := range sorted {
		if i > 0 && sorted[i-1].Value != s.Value {
			rank = int64(i) + 1
		}
		out[s.ID] = idRank{Rank: rank, Value: s.Value}
	}
	return out
}

// saveYearRanks は年間順位を users/{id}.year_ranks.{年} に書く。
// 値を上書きするだけなので、締めをやり直しても同じ結果になる(冪等)。
func saveYearRanks(ctx context.Context, client *firestore.Client, yearKey string, results map[string]yearRankResult) error {
	bw := client.BulkWriter(ctx)
	jobs := make([]*firestore.BulkWriterJob, 0, len(results))
	for id, r := range results {
		job, err := bw.Set(client.Collection("users").Doc(id), map[string]interface{}{
			"year_ranks": map[string]interface{}{yearKey: map[string]interface{}{
				"battle_rank":  r.BattleRank,
				"battle_value": r.BattleValue,
				"points_rank":  r.PointsRank,
				"points_value": r.PointsValue,
			}},
		}, firestore.MergeAll)
		if err != nil {
			bw.End()
			return err
		}
		jobs = append(jobs, job)
	}
	bw.End()
	for _, job := range jobs {
		if _, err := job.Results(); err != nil {
			return err
		}
	}
	return nil
}
