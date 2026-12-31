// ランキングキャッシュ更新(rankingUpdate)スケジュール関数のGo実装。
//
// Node版(app/functions/index.js の exports.rankingUpdate、60分毎)からの移植。
// ユーザーが待つHTTPエンドポイントではないためコールドスタート短縮の恩恵は
// 無いが、実行時間短縮による課金削減とコード基盤の統一を目的に移植する
// (詳細は docs/backend.md「スケジュール関数のGo移植」を参照)。
//
// Pub/Sub(Cloud Scheduler経由)トリガーのためHTTPトリガーの他エンドポイントとは
// デプロイ方法が異なる(--trigger-topic。functions-go/README.md参照)。
package gofunctions

import (
	"context"
	"log"
	"time"

	"cloud.google.com/go/firestore"
	"github.com/GoogleCloudPlatform/functions-framework-go/functions"
	cloudevents "github.com/cloudevents/sdk-go/v2"
	"google.golang.org/api/iterator"
)

func init() {
	functions.CloudEvent("RankingUpdateGo", rankingUpdateHandler)
}

func rankingUpdateHandler(ctx context.Context, _ cloudevents.Event) error {
	client, err := getFirestoreClient(ctx)
	if err != nil {
		log.Printf("rankingUpdate: getFirestoreClient error: %v", err)
		return err
	}
	return runRankingUpdate(ctx, client)
}

type rankingUpdateUserDoc struct {
	// ID は users のドキュメントID(github_id)。期間ランキングの基準値や
	// 参拝ログの突き合わせに使うため、読み取り時に手で入れる。
	ID          string `firestore:"-"`
	DisplayName string `firestore:"display_name"`
	ScreenName  string `firestore:"screen_name"`
	ImagePath   string `firestore:"image_path"`
	Exp         int64  `firestore:"exp"`
	Status      struct {
		Total int64 `firestore:"total"`
	} `firestore:"status"`
	// LastSanpai は最後に参拝した時刻。期間ランキングで「その期間に本当に
	// 参拝したか」を判定するのに使う(sanpaiedSince 参照)。
	LastSanpai time.Time `firestore:"last_sanpai"`
}

func runRankingUpdate(ctx context.Context, client *firestore.Client) error {
	// Node版は `.orderBy("status.total","desc")` の後にもう一度
	// `.sort((a,b) => b.battlePoint - a.battlePoint)` しているが、
	// `battlePoint`(camelCase)は存在しないフィールド名のタイプミスで、
	// 常に `undefined - undefined = NaN` を返す。V8の配列ソートは
	// 比較関数がNaNを返す場合、実質的に要素の順序を変えない(既存の並び=
	// Firestoreクエリのorderby順をそのまま維持する)ため、この再ソートは
	// 事実上のno-opになっている。Go版は最初から不要な再ソートを行わず、
	// Firestoreクエリの結果順(status.total降順)をそのまま使う。
	//
	// また orderBy は Firestore の仕様上、対象フィールドを持たないドキュメントを
	// 自動的に除外するため、`status` 未計算のユーザーによる例外(Node版で言う
	// `.status.total` の undefined参照)は発生し得ない。exp を持たないユーザーも
	// 同様にぽいんとランキングから除外される(参拝経験ゼロのユーザー)。
	battleUsers, err := fetchRankingUsers(ctx, client, "status.total")
	if err != nil {
		return err
	}
	battleRanks := assignCompetitionRanks(battleUsers, func(u rankingUpdateUserDoc) int64 { return u.Status.Total })
	ranking := make([]rankingEntry, len(battleUsers))
	for i, u := range battleUsers {
		ranking[i] = rankingEntry{
			DisplayName: u.DisplayName,
			ScreenName:  u.ScreenName,
			ImagePath:   u.ImagePath,
			BattlePoint: u.Status.Total,
			Rank:        battleRanks[i],
		}
	}

	// ぽいんと(exp)ランキング。戦闘力(status.total)とは別軸の指標なので
	// クエリも別に発行する(exp はあるが status 未計算、の逆パターンも拾える)。
	pointUsers, err := fetchRankingUsers(ctx, client, "exp")
	if err != nil {
		return err
	}
	pointRanks := assignCompetitionRanks(pointUsers, func(u rankingUpdateUserDoc) int64 { return u.Exp })
	pointsRanking := make([]pointsRankingEntry, len(pointUsers))
	for i, u := range pointUsers {
		pointsRanking[i] = pointsRankingEntry{
			DisplayName: u.DisplayName,
			ScreenName:  u.ScreenName,
			ImagePath:   u.ImagePath,
			Point:       u.Exp,
			Rank:        pointRanks[i],
		}
	}

	// トータルを先に書く。この後の期間の処理(締めは月初・年初に時間が掛かる)が
	// 関数の制限時間に掛かっても、トータルの更新までは巻き添えにしない。
	cacheRef := client.Collection("cache_data").Doc("ranking_cache")
	if _, err := cacheRef.Set(ctx, map[string]interface{}{
		"ranking":        ranking,
		"points_ranking": pointsRanking,
		"latest_update":  firestore.ServerTimestamp,
	}, firestore.MergeAll); err != nil {
		return err
	}

	// 期間ランキング(週間・月間・年間)。失敗してもエラーにしない
	// (期間分は前回値がMergeAllで残るため、次の実行で追いつく)。
	periodData := map[string]interface{}{}
	if err := appendPeriodRankings(ctx, client, periodData, battleUsers, pointUsers, rankingNow()); err != nil {
		log.Printf("rankingUpdate: period rankings skipped: %v", err)
	}
	if len(periodData) == 0 {
		return nil
	}
	_, err = cacheRef.Set(ctx, periodData, firestore.MergeAll)
	return err
}

// rankingNow は期間の判定に使う現在時刻。テストで差し替える。
var rankingNow = time.Now

// appendPeriodRankings は週間・月間のランキングを data に足し、年間のランキングを
// 別ドキュメント(cache_data/ranking_cache_year)に書く。
//
// どちらの指標も獲得ログの合計。せんとうりょくは参拝直後の反映を優先して毎回、
// ぽいんとは3時間ごとに間引く(間引いた回は MergeAll によって前回の値が残る)。
func appendPeriodRankings(ctx context.Context, client *firestore.Client, data map[string]interface{}, battleUsers, pointUsers []rankingUpdateUserDoc, now time.Time) error {
	weekStart, monthStart, weekKey, monthKey := periodBounds(now)
	yearStart, yearKey := yearBounds(now)

	state, err := loadPeriodState(ctx, client)
	if err != nil {
		return err
	}

	// 表示情報は既に読み込み済みのユーザー一覧から引く(追加の読み取りをしない)。
	profiles := make(map[string]rankingProfile, len(pointUsers)+len(battleUsers))
	for _, list := range [][]rankingUpdateUserDoc{battleUsers, pointUsers} {
		for _, u := range list {
			profiles[u.ID] = rankingProfile{DisplayName: u.DisplayName, ScreenName: u.ScreenName, ImagePath: u.ImagePath}
		}
	}

	// 期間が変わっていたら閉じた期間を確定させる。締めは間引きに関係なく走る。
	//
	// 締めに失敗した期間はキーを進めない。進めてしまうと次の実行では期間の
	// 変化が検出されず、その期間は二度と締められなくなる。据え置けば次の実行で
	// 自動的に再試行される(値はログの範囲集計なので、いつ締めても同じ結果)。
	closings := detectClosings(state, weekKey, monthKey, yearKey)
	failed := make(map[string]bool, len(closings)+1)
	// 年間ランキングを入れた後の最初の実行だけ、前の年が締められていなければ締める。
	if first, err := firstRunYearClosing(ctx, client, state, yearStart); err != nil {
		log.Printf("rankingUpdate: 前年の締めの確認に失敗(次の実行で再試行): %v", err)
		failed["year"] = true
	} else if first != nil {
		closings = append(closings, *first)
	}
	for _, c := range closings {
		if err := closeOne(ctx, client, c, profiles); err != nil {
			log.Printf("rankingUpdate: close %s %s failed (次の実行で再試行): %v", c.Type, c.Key, err)
			failed[c.Type] = true
		}
	}
	next := *state
	if !failed["week"] {
		next.WeekKey = weekKey
	}
	if !failed["month"] {
		next.MonthKey = monthKey
	}
	if !failed["year"] {
		next.YearKey = yearKey
	}
	if next != *state {
		if err := savePeriodState(ctx, client, &next); err != nil {
			return err
		}
	}

	// 年間の基準(締め済みの月までの合計)。失敗しても週間・月間は止めない。
	// 基準が追いついていない状態で今月ぶんを足すと閉じた月が抜けた値になるので、
	// 失敗した回は年間を書かずに前回の値を残す。
	yearBase, err := advanceYearBase(ctx, client, yearStart, yearKey, monthStart)
	if err != nil {
		log.Printf("rankingUpdate: 年間の基準を進められなかった(年間は前回の値のまま): %v", err)
		yearBase = nil
	}
	yearData := map[string]interface{}{}
	// 週間・月間の集計が途中で失敗しても、そこまでに出来た年間のぶんは書く。
	defer func() {
		if len(yearData) == 0 {
			return
		}
		if _, err := client.Collection("cache_data").Doc("ranking_cache"+yearCacheDocSuffix).Set(ctx, yearData, firestore.MergeAll); err != nil {
			log.Printf("rankingUpdate: 年間ランキングを書けなかった: %v", err)
		}
	}()

	weekBattle, monthBattle, err := aggregateBattlePoints(ctx, client, weekStart, monthStart)
	if err != nil {
		return err
	}
	putPeriodRanking(data, "battle_week", pointScores(weekBattle, profiles))
	putPeriodRanking(data, "battle_month", pointScores(monthBattle, profiles))
	if yearBase != nil {
		putYearRanking(yearData, "battle", yearKey, pointScores(yearTotals(yearBase.Battle, monthBattle), profiles))
	}

	if !shouldAggregateSanpaiPoints(now) {
		return nil
	}

	weekPoints, monthPoints, err := aggregateSanpaiPoints(ctx, client, weekStart, monthStart)
	if err != nil {
		return err
	}
	putPeriodRanking(data, "points_week", pointScores(weekPoints, profiles))
	putPeriodRanking(data, "points_month", pointScores(monthPoints, profiles))
	if yearBase != nil {
		putYearRanking(yearData, "points", yearKey, pointScores(yearTotals(yearBase.Points, monthPoints), profiles))
	}
	return nil
}

// closeOne は期間を1つ締める。
//
// 年は1年ぶんのログを読むので、読み取りに使う時間を区切る(yearCloseTimeout)。
// 区切りに掛かった年はキーが進まず次の実行でやり直すが、毎回読み切れない規模に
// なった場合は rankingCloseRetryGo(時間が長い)を手でキックして締める。そのとき
// こちらが同じ年を読み直し続けないよう、既にアーカイブがある年は締め済みとして
// 扱う(年のキーが進み、やり直しが止まる)。
func closeOne(ctx context.Context, client *firestore.Client, c periodClosing, profiles map[string]rankingProfile) error {
	if c.Type != "year" {
		return closePeriod(ctx, client, c.Type, c.Key, c.Start, c.End, profiles)
	}
	exists, err := archiveExists(ctx, client, c.Type, c.Key)
	if err != nil {
		return err
	}
	if exists {
		log.Printf("rankingUpdate: year %s は既に締め済み。何もしない", c.Key)
		return nil
	}
	return closePeriodWithin(ctx, client, yearCloseTimeout, c.Type, c.Key, c.Start, c.End, profiles)
}

// fetchRankingUsers は users コレクションを指定フィールドの降順で全件取得する。
// orderBy の仕様により、対象フィールドを持たないドキュメントは結果に含まれない。
func fetchRankingUsers(ctx context.Context, client *firestore.Client, orderField string) ([]rankingUpdateUserDoc, error) {
	iter := client.Collection("users").OrderBy(orderField, firestore.Desc).Documents(ctx)
	defer iter.Stop()

	var users []rankingUpdateUserDoc
	for {
		doc, err := iter.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, err
		}
		var u rankingUpdateUserDoc
		if err := doc.DataTo(&u); err != nil {
			return nil, err
		}
		u.ID = doc.Ref.ID
		users = append(users, u)
	}
	return users, nil
}

// assignCompetitionRanks は降順ソート済みのユーザー列に競技ランキング方式の
// 順位を割り当てる(同点は同順位、次の順位は人数分飛ぶ)。
func assignCompetitionRanks(users []rankingUpdateUserDoc, value func(rankingUpdateUserDoc) int64) []int64 {
	ranks := make([]int64, len(users))
	tempRank := int64(1)
	tempPoint := int64(-1)
	for i := range users {
		v := value(users[i])
		if tempPoint != v {
			tempRank = int64(i) + 1
			tempPoint = v
		}
		ranks[i] = tempRank
	}
	return ranks
}
