// ランキング表示(ranking)エンドポイントのGo実装。
//
// Node版(app/functions/index.js の exports.ranking)からの移植であり、
// コールドスタートを短縮するために Go/Cloud Run functions として個別に
// デプロイする(関数名は rankingGo。既存の ranking(Node) とは別関数として
// 共存させ、フロントエンドの切替タイミングを制御できるようにしている)。
//
// 挙動はNode版と同一にすることを優先し、独自の改善は入れていない
// (詳細は docs/backend.md「ranking エンドポイントのGo移植」を参照)。
package gofunctions

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"

	"cloud.google.com/go/firestore"
	"github.com/GoogleCloudPlatform/functions-framework-go/functions"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
)

func init() {
	functions.HTTP("RankingGo", rankingHandler)
}

// rankingEntry は cache_data/ranking_cache ドキュメントの ranking 配列の1要素。
type rankingEntry struct {
	DisplayName string `firestore:"display_name" json:"display_name"`
	ScreenName  string `firestore:"screen_name" json:"screen_name"`
	ImagePath   string `firestore:"image_path" json:"image_path"`
	BattlePoint int64  `firestore:"battle_point" json:"battle_point"`
	Rank        int64  `firestore:"rank" json:"rank"`
}

// pointsRankingEntry は cache_data/ranking_cache ドキュメントの
// points_ranking 配列の1要素(ぽいんと=ユーザーの exp によるランキング)。
type pointsRankingEntry struct {
	DisplayName string `firestore:"display_name" json:"display_name"`
	ScreenName  string `firestore:"screen_name" json:"screen_name"`
	ImagePath   string `firestore:"image_path" json:"image_path"`
	Point       int64  `firestore:"point" json:"point"`
	Rank        int64  `firestore:"rank" json:"rank"`
}

// rankingCacheDoc は cache_data/ranking_cache ドキュメントの形状。
// latest_update(Firestore Timestamp)はNode版のJSON化形式
// (`_seconds`/`_nanoseconds`)を再現するため DataTo ではなく DataAt で個別に取得する
// (extractTimestampField 参照)。
type rankingCacheDoc struct {
	Ranking       []rankingEntry       `firestore:"ranking"`
	PointsRanking []pointsRankingEntry `firestore:"points_ranking"`

	// 期間ランキング(週間・月間)。*_top は表示情報つきの上位、*_ranks は
	// 圏外の「あなたの順位」を引くための全ユーザー分の軽量リスト。
	// いずれも後付けフィールドなので、未集計の間は空のまま返す。
	BattleWeekTop    []periodEntry     `firestore:"battle_week_top"`
	BattleWeekRanks  []periodRankEntry `firestore:"battle_week_ranks"`
	BattleMonthTop   []periodEntry     `firestore:"battle_month_top"`
	BattleMonthRanks []periodRankEntry `firestore:"battle_month_ranks"`
	PointsWeekTop    []periodEntry     `firestore:"points_week_top"`
	PointsWeekRanks  []periodRankEntry `firestore:"points_week_ranks"`
	PointsMonthTop   []periodEntry     `firestore:"points_month_top"`
	PointsMonthRanks []periodRankEntry `firestore:"points_month_ranks"`
}

// firestoreTimestampRaw は Node版の Firestore Timestamp を JSON.stringify した際の
// 形状 `{"_seconds":..., "_nanoseconds":...}` を再現するための型
// (@google-cloud/firestore の Timestamp クラスは toJSON を持たず、
// プライベートでない `_seconds`/`_nanoseconds` フィールドがそのまま出力される)。
// フロントエンド(web/components/ranking.vue)は現状この値を表示に使っていないが、
// レスポンス形状の等価性のために踏襲する。
type firestoreTimestampRaw struct {
	Seconds     int64 `json:"_seconds"`
	Nanoseconds int64 `json:"_nanoseconds"`
}

// periodRankingResponse は1つの期間ランキング(例: 週間せんとうりょく)。
type periodRankingResponse struct {
	Ranking []periodEntry    `json:"ranking"`
	MyRank  *periodRankEntry `json:"my_rank,omitempty"`
}

type rankingResponse struct {
	Ranking       []rankingEntry         `json:"ranking"`
	PointsRanking []pointsRankingEntry   `json:"points_ranking"`
	LatestUpdate  *firestoreTimestampRaw `json:"latest_update,omitempty"`
	MyRank        *rankingEntry          `json:"my_rank,omitempty"`
	MyPointRank   *pointsRankingEntry    `json:"my_point_rank,omitempty"`
	// Periods のキーは "{battle,points}_{week,month,year}"。フロントは選択中の
	// 指標×期間で引く。
	Periods map[string]periodRankingResponse `json:"periods"`
	// BattleYearSince は、今年の年間せんとうりょくが年の途中からの集計のときの
	// 開始日("2026-07-01")。年の全体が集計できていれば空(battleSince)。
	BattleYearSince string `json:"battle_year_since,omitempty"`
}

func rankingHandler(w http.ResponseWriter, r *http.Request) {
	setCORSHeaders(w, r)
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Methods", "GET,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type,Authorization")
		w.WriteHeader(http.StatusNoContent)
		return
	}

	ctx := r.Context()
	client, err := getFirestoreClient(ctx)
	if err != nil {
		log.Printf("ranking: getFirestoreClient error: %v", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	screenName := r.URL.Query().Get("screen_name")

	resp, err := buildRankingResponse(ctx, client, screenName)
	if err != nil {
		// Node版は cache_data/ranking_cache が未作成の場合に例外化させる処理を
		// 特に catch していない(rankingUpdate スケジュール関数が定期的に作成する
		// 前提)。Go版もこのケースは異常系として internal error を返す。
		log.Printf("ranking: buildRankingResponse error: %v", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	setRankingCacheHeaders(w, screenName)
	writeJSON(w, http.StatusOK, resp)
}

// setRankingCacheHeaders はランキング応答のキャッシュ方針を設定する。
//
// ランキングの元データ(cache_data/ranking_cache)はスケジュール関数
// rankingUpdate が毎時(0 * * * *)更新するだけで、それ以外では変化しない。
// にもかかわらず現状は表示の度に関数実行 → Firestore読み取りが走るため、
// CDN(Firebase Hosting 等)のエッジでキャッシュさせて関数・Firestoreへの
// 到達自体を減らす。
//
// ただし screen_name 付きの応答は my_rank(その利用者自身の順位)を含む
// 個人化データなので、共有キャッシュに載せると他人に別人の順位が返る事故に
// なる。個人化応答はキャッシュさせず(no-store)、全員共通のグローバル応答
// (screen_name 無し・トップ画面や未ログイン閲覧で叩かれる最多経路)だけを
// 共有キャッシュ可能にする。
//
// グローバル応答の値: max-age=60(ブラウザは最大1分)、s-maxage=300(CDN
// エッジは最大5分)。元データは最短でも毎時更新なので5分の陳腐化は問題なく、
// stale-while-revalidate=600 で TTL 失効時も古い値を返しつつ裏で更新して
// 待ち時間を出さない。
func setRankingCacheHeaders(w http.ResponseWriter, screenName string) {
	if screenName != "" {
		// 個人化応答はどの階層にも保存させない。
		w.Header().Set("Cache-Control", "private, no-store")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=60, s-maxage=300, stale-while-revalidate=600")
}

func buildRankingResponse(ctx context.Context, client *firestore.Client, screenName string) (rankingResponse, error) {
	return buildRankingResponseFromDoc(ctx, client, "ranking_cache", screenName, rankingNow())
}

// buildRankingResponseFromDoc は buildRankingResponse の本体。ドキュメントIDと
// 現在時刻を引数にしているのはテストで独立したドキュメント・固定の時刻を
// 使えるようにするため。年間は docID + "_year" のドキュメントから読む。
func buildRankingResponseFromDoc(ctx context.Context, client *firestore.Client, docID, screenName string, now time.Time) (rankingResponse, error) {
	// 年間は別ドキュメントなので、本体と並べて読む(待ち時間を足さない)。
	yearCh := make(chan yearRankingCacheDoc, 1)
	go func() {
		yearCh <- loadYearRankingCache(ctx, client, docID+yearCacheDocSuffix)
	}()

	snap, err := client.Collection("cache_data").Doc(docID).Get(ctx)
	if err != nil {
		return rankingResponse{}, err
	}

	var doc rankingCacheDoc
	rawSeconds, rawNanos, hasLatestUpdate := extractTimestampField(snap, "latest_update")
	if err := snap.DataTo(&doc); err != nil {
		return rankingResponse{}, err
	}
	if doc.Ranking == nil {
		// Node版は rankingData.ranking が undefined だと `.slice()` 呼び出しで
		// 例外化する(未捕捉、呼び出し元で500になる)。Go版が `ranking: null` を
		// 200で返すと「キャッシュ破損を握りつぶして正常応答する」ことになり
		// Node版よりも実害を隠してしまうため、同様にエラーとして扱う。
		return rankingResponse{}, fmt.Errorf("ranking_cache document %q has no ranking field", docID)
	}

	top := doc.Ranking
	if len(top) > 100 {
		top = top[:100]
	}

	// points_ranking は後付けフィールドのため、rankingUpdateGo の新版が一度
	// 走るまではドキュメントに存在しない。ranking と違って欠落をエラーには
	// せず、空配列として返す(フロントは空タブを表示するだけで壊れない)。
	pointsTop := doc.PointsRanking
	if pointsTop == nil {
		pointsTop = []pointsRankingEntry{}
	}
	if len(pointsTop) > 100 {
		pointsTop = pointsTop[:100]
	}

	resp := rankingResponse{
		Ranking:       top,
		PointsRanking: pointsTop,
		Periods: map[string]periodRankingResponse{
			"battle_week":  buildPeriodResponse(doc.BattleWeekTop, doc.BattleWeekRanks, screenName),
			"battle_month": buildPeriodResponse(doc.BattleMonthTop, doc.BattleMonthRanks, screenName),
			"points_week":  buildPeriodResponse(doc.PointsWeekTop, doc.PointsWeekRanks, screenName),
			"points_month": buildPeriodResponse(doc.PointsMonthTop, doc.PointsMonthRanks, screenName),
		},
	}
	yearStart, yearKey := yearBounds(now)
	resp.BattleYearSince = battleSince(yearStart, yearStart.AddDate(1, 0, 0))
	battleYear, pointsYear := currentYearRankings(<-yearCh, yearKey)
	resp.Periods["battle_year"] = buildPeriodResponse(battleYear.top, battleYear.ranks, screenName)
	resp.Periods["points_year"] = buildPeriodResponse(pointsYear.top, pointsYear.ranks, screenName)
	if hasLatestUpdate {
		resp.LatestUpdate = &firestoreTimestampRaw{Seconds: rawSeconds, Nanoseconds: rawNanos}
	}
	if screenName != "" {
		for i := range doc.Ranking {
			if doc.Ranking[i].ScreenName == screenName {
				resp.MyRank = &doc.Ranking[i]
				break
			}
		}
		for i := range doc.PointsRanking {
			if doc.PointsRanking[i].ScreenName == screenName {
				resp.MyPointRank = &doc.PointsRanking[i]
				break
			}
		}
	}
	return resp, nil
}

// loadYearRankingCache は年間ランキングのキャッシュを読む。年間は後付けの機能
// なので、未作成・読み取り失敗はエラーにせず空として扱う(フロントは空の期間を
// トータル表示にフォールバックする。週間・月間まで巻き添えにしない)。
func loadYearRankingCache(ctx context.Context, client *firestore.Client, docID string) yearRankingCacheDoc {
	var doc yearRankingCacheDoc
	snap, err := client.Collection("cache_data").Doc(docID).Get(ctx)
	if err != nil {
		if grpcstatus.Code(err) != codes.NotFound {
			log.Printf("ranking: year cache %q read error: %v", docID, err)
		}
		return doc
	}
	if err := snap.DataTo(&doc); err != nil {
		log.Printf("ranking: year cache %q decode error: %v", docID, err)
		return yearRankingCacheDoc{}
	}
	return doc
}

// yearRankingPart は年間ランキング1指標ぶん(上位と全員の順位)。
type yearRankingPart struct {
	top   []periodEntry
	ranks []periodRankEntry
}

// currentYearRankings は年間のキャッシュから、今の年のぶんだけを取り出す(純関数)。
// 年が変わった直後は、新しい年の値が書かれるまで前の年の値が残っているので、
// 印(*_year_key)が今の年と違う指標は空にする。
func currentYearRankings(doc yearRankingCacheDoc, yearKey string) (battle, points yearRankingPart) {
	if doc.BattleYearKey == yearKey {
		battle = yearRankingPart{top: doc.BattleYearTop, ranks: doc.BattleYearRanks}
	}
	if doc.PointsYearKey == yearKey {
		points = yearRankingPart{top: doc.PointsYearTop, ranks: doc.PointsYearRanks}
	}
	return battle, points
}

// buildPeriodResponse は期間ランキングの応答を1つ組む。
// ranking は常に非nil(未集計の期間は空配列)にして、フロントが「まだ記録が
// 無い」をそのまま判定してトータル表示にフォールバックできるようにする。
// my_rank は上位圏外でも引けるよう、全ユーザー分の *_ranks から探す。
func buildPeriodResponse(top []periodEntry, ranks []periodRankEntry, screenName string) periodRankingResponse {
	resp := periodRankingResponse{Ranking: top}
	if resp.Ranking == nil {
		resp.Ranking = []periodEntry{}
	}
	if len(resp.Ranking) > 100 {
		resp.Ranking = resp.Ranking[:100]
	}
	if screenName == "" {
		return resp
	}
	for i := range ranks {
		if ranks[i].ScreenName == screenName {
			resp.MyRank = &ranks[i]
			break
		}
	}
	return resp
}

// extractTimestampField は DocumentSnapshot から生の Firestore Timestamp
// (秒・ナノ秒)を取り出す。Node版がJSON化した際の `_seconds`/`_nanoseconds`
// 形式を再現するために time.Time の内部値をそのまま使う。
func extractTimestampField(snap *firestore.DocumentSnapshot, field string) (seconds, nanoseconds int64, ok bool) {
	v, err := snap.DataAt(field)
	if err != nil {
		return 0, 0, false
	}
	t, ok := v.(time.Time)
	if !ok {
		return 0, 0, false
	}
	return t.Unix(), int64(t.Nanosecond()), true
}
