// 参拝処理(sanpai)エンドポイントのGo実装。
//
// Node版(app/functions/index.js の exports.sanpai)からの移植であり、
// コールドスタートを短縮するために Go/Cloud Run functions として個別に
// デプロイする(関数名は sanpaiGo。既存の sanpai(Node) とは別関数として
// 共存させ、フロントエンドの切替タイミングを制御できるようにしている)。
//
// 挙動はNode版と同一にすることを優先している。例外はボーナスタイム
// (computeAddExp / bonus_calendar.go)で、これは Go 版で新たに入れたもの。
// 検証中に見つかった既存(Node版)の挙動上の注意点は docs/backend.md
// 「sanpai エンドポイントのGo移植」を参照。
package gofunctions

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"cloud.google.com/go/firestore"
	firebase "firebase.google.com/go/v4"
	"firebase.google.com/go/v4/auth"
	"github.com/GoogleCloudPlatform/functions-framework-go/functions"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/428lab/debug-shrine/functions-go/internal/performance"
)

func init() {
	functions.HTTP("SanpaiGo", sanpaiHandler)
}

// bonusBranches はNode版 bonus_branchs と同一のパターン一覧。
// 各パターンは "^" + pattern + "$" として repo.name に照合する。
var bonusBranches = []string{
	"428lab/.*",
	"nostr-jp/.*",
	"penpenpng/rx-nostr",
	"akiomik/nosvelte",
}

var bonusBranchRegexps = compileBonusBranchRegexps(bonusBranches)

func compileBonusBranchRegexps(patterns []string) []*regexp.Regexp {
	res := make([]*regexp.Regexp, 0, len(patterns))
	for _, p := range patterns {
		res = append(res, regexp.MustCompile("^"+p+"$"))
	}
	return res
}

func matchesBonusBranch(repoName string) bool {
	for _, re := range bonusBranchRegexps {
		if re.MatchString(repoName) {
			return true
		}
	}
	return false
}

// lab428Regexp は bonusBranches の "428lab/.*" と同じパターン。
// よつやの日(4/28)だけ 428lab への貢献の加点を増やすために使う。
var lab428Regexp = regexp.MustCompile("^428lab/.*$")

// lab428YotsuyaBonus はよつやの日の 428lab のイベント1件あたりの加点(他の日は +1)。
const lab428YotsuyaBonus = 2

func is428labRepo(name string) bool {
	return lab428Regexp.MatchString(name)
}

// bonusBreakdown はボーナスタイムの内訳。各 kind に該当したイベント数と、
// ボーナスが無かった場合の式(1 + floor(n/5) + b)との差分。
type bonusBreakdown struct {
	Yotsuya         int
	YearEnd         int
	Holiday         int
	Lab428OnYotsuya int
	BonusPoint      int
}

// computeAddExp は参拝1回で得るぽいんとを計算する(純関数)。
//
//	addExp = basePoint + floor(Σ mag(day_i) / 5) + Σ rb_i
//
// mag は各イベントの created_at を JST で日付にしたものの倍率(bonus_calendar.go)。
// rb は bonusBranches に一致すれば +1、ただしよつやの日の 428lab は +2。
// 基礎点 basePoint は日付に紐付かないので倍率をかけない。
// すべて平日なら現行式 basePoint + floor(n/5) + b と一致する。
func computeAddExp(basePoint int, items []feedItem) (int, bonusBreakdown) {
	var bd bonusBreakdown
	sumMag := 0
	rb := 0
	legacyRB := 0
	for _, it := range items {
		mag := 1
		yotsuya := false
		if created, err := time.Parse(time.RFC3339, it.Event.CreatedAt); err == nil {
			day := bonusDay(created)
			mag = bonusMagnitude(day)
			yotsuya = isYotsuyaDay(day)
		}
		switch mag {
		case bonusMagYotsuya:
			bd.Yotsuya++
		case bonusMagYearEnd:
			bd.YearEnd++
		case bonusMagHoliday:
			bd.Holiday++
		}
		sumMag += mag

		name := it.Event.Repo.Name
		if matchesBonusBranch(name) {
			legacyRB++
			if yotsuya && is428labRepo(name) {
				rb += lab428YotsuyaBonus
				bd.Lab428OnYotsuya++
			} else {
				rb++
			}
		}
	}
	addExp := basePoint + sumMag/5 + rb
	bd.BonusPoint = addExp - (basePoint + len(items)/5 + legacyRB)
	return addExp, bd
}

// buildBonusMsg は参拝結果に出すボーナスタイムの文言を組み立てる。
// 項目の順は固定で、0件の項は出さない。何も該当しなければ空文字。
func buildBonusMsg(bd bonusBreakdown) string {
	var parts []string
	if bd.Yotsuya > 0 {
		parts = append(parts, fmt.Sprintf("よつやの日 ×%d %d件", bonusMagYotsuya, bd.Yotsuya))
	}
	if bd.YearEnd > 0 {
		parts = append(parts, fmt.Sprintf("年末年始 ×%d %d件", bonusMagYearEnd, bd.YearEnd))
	}
	if bd.Holiday > 0 {
		parts = append(parts, fmt.Sprintf("土日・祝日 ×%d %d件", bonusMagHoliday, bd.Holiday))
	}
	if bd.Lab428OnYotsuya > 0 {
		parts = append(parts, fmt.Sprintf("428lab ×%d %d件", lab428YotsuyaBonus, bd.Lab428OnYotsuya))
	}
	if len(parts) == 0 {
		return ""
	}
	return "ボーナスタイム: " + strings.Join(parts, " / ")
}

// sanpaiConfig は Node版 sanpai 定数(add_point/next_time)相当。
// next_time はプロジェクト(dev/prod)ごとに値が異なるため、Node版の
// `projectID == 'd-shrine' ? 300 : 60` を再現する代わりに、デプロイ時に
// 環境変数で明示的に注入する(dev: 60, prod: 300)。
type sanpaiConfig struct {
	AddPoint int
	NextTime int // seconds
}

func loadSanpaiConfig() sanpaiConfig {
	nextTime := 60
	if v := os.Getenv("SANPAI_NEXT_TIME_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			nextTime = n
		}
	}
	return sanpaiConfig{AddPoint: 1, NextTime: nextTime}
}

var (
	firebaseAuthOnce   sync.Once
	firebaseAuthClient *auth.Client
	firebaseAuthErr    error
)

func getFirebaseAuthClient(ctx context.Context) (*auth.Client, error) {
	firebaseAuthOnce.Do(func() {
		app, err := firebase.NewApp(ctx, nil)
		if err != nil {
			firebaseAuthErr = err
			return
		}
		firebaseAuthClient, firebaseAuthErr = app.Auth(ctx)
	})
	return firebaseAuthClient, firebaseAuthErr
}

// Node版(axios)はクライアント側タイムアウトを設定していないため、Go版も揃える
// (呼び出し全体の上限は Cloud Run functions のリクエストタイムアウト設定で担保する)。
var githubHTTPClient = &http.Client{}

// githubAPIBaseURL はテストでモックサーバーに差し替えるためのフック。
var githubAPIBaseURL = "https://api.github.com"

// githubEvent は GitHub Events API のイベントのうち、sanpai のロジックが
// 参照するフィールドのみを表す(保存には元のraw JSONバイト列をそのまま使う)。
type githubEvent struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	CreatedAt string `json:"created_at"`
	Payload   any    `json:"payload"`
	Repo      struct {
		Name string `json:"name"`
	} `json:"repo"`
}

// feedItem は1件のアクティビティを、フィルタ・保存双方に必要な形でまとめたもの。
type feedItem struct {
	Raw   json.RawMessage
	Event githubEvent
}

// firestoreBatchMaxWrites は Firestore の書き込みバッチ1回あたりの上限。
const firestoreBatchMaxWrites = 500

// githubFeedPerPage は1ページあたりの取得件数(Events APIの上限)。
const githubFeedPerPage = 100

// githubFeedMaxPages は遡るページ数の上限。Events API は最大300件(100件×3ページ)
// までしか返さないため、それ以上は要求しても無駄。
const githubFeedMaxPages = 3

// fetchGitHubFeed は GitHub Events API から公開アクティビティを取得する。
//
// 以前は1ページ(100件)だけ取って終わりだったため、前回の参拝から公開イベントが
// 100件を超えると超過分を永久に取りこぼしていた(90日を過ぎると GitHub からも
// 返らなくなるため、後から拾い直せない)。since(前回の参拝時刻)まで遡って取る。
//
// 取得済みの範囲に入ったページで打ち切るので、普段の参拝は1リクエストのまま。
// 全ページ舐めるのは初回参拝や、久しぶりの参拝で100件を超えている人だけ。
func fetchGitHubFeed(ctx context.Context, username string, since time.Time) ([]feedItem, error) {
	var all []feedItem
	// ページの取得中に新しいイベントが増えると窓がずれ、同じイベントが2つの
	// ページに載ることがある。重複したまま返すと、同一バッチ内で同じドキュメントへ
	// 2回書くことになり Firestore に弾かれる(参拝そのものが失敗する)うえ、
	// ポイントと能力値も二重計上になる。1ページだけ取っていた頃は GitHub が
	// ページ内のID一意を保証していたので起きなかった。
	seen := make(map[string]bool)
	for page := 1; page <= githubFeedMaxPages; page++ {
		items, err := fetchGitHubFeedPage(ctx, username, page)
		if err != nil {
			// 途中のページで失敗したら参拝ごと失敗させる。ここで取れた分だけで
			// 進めると last_sanpai が進んでしまい、取れなかったイベントを
			// 二度と拾えなくなる(取りこぼしを止めるための変更なので本末転倒)。
			// 失敗しても last_sanpai は書き換えないため、やり直せる。
			return nil, err
		}
		for _, it := range items {
			if it.Event.ID != "" && seen[it.Event.ID] {
				continue
			}
			seen[it.Event.ID] = true
			all = append(all, it)
		}
		// 最終ページ(埋まっていない)ならこれ以上は無い。
		if len(items) < githubFeedPerPage {
			break
		}
		// 集計済みの時刻まで遡れたら十分。
		if reachedSince(items, since) {
			break
		}
	}
	return all, nil
}

// sanpaiLookback は前回の参拝より前に遡って読む幅(GitHub の公開イベントの遅れより長く)。
const sanpaiLookback = 24 * time.Hour

// newFeedItems は取得したイベントから、まだ集計していないものを選ぶ。
// since(前回の参拝)より後は新着。fetchSince〜since の重なりは、保存済み
// (github_activities に同じ ID がある)なら集計済みとして飛ばす。
func newFeedItems(ctx context.Context, client *firestore.Client, userRef *firestore.DocumentRef, feed []feedItem, since, fetchSince time.Time) ([]feedItem, error) {
	var fresh, overlap []feedItem
	for _, it := range feed {
		created, err := time.Parse(time.RFC3339, it.Event.CreatedAt)
		if err != nil || !created.After(fetchSince) {
			continue
		}
		if created.After(since) {
			fresh = append(fresh, it)
		} else if it.Event.ID != "" {
			overlap = append(overlap, it)
		}
	}
	if len(overlap) == 0 {
		return fresh, nil
	}
	refs := make([]*firestore.DocumentRef, len(overlap))
	for i, it := range overlap {
		refs[i] = userRef.Collection("github_activities").Doc(it.Event.ID)
	}
	snaps, err := client.GetAll(ctx, refs)
	if err != nil {
		return nil, err
	}
	for i, snap := range snaps {
		if !snap.Exists() {
			fresh = append(fresh, overlap[i])
		}
	}
	return fresh, nil
}

// hasLateItem は、累積済みの最大時刻(lastCreatedAt)以前のイベントがあるか(純関数)。
func hasLateItem(items []feedItem, lastCreatedAt string) bool {
	if lastCreatedAt == "" {
		return false
	}
	last, err := time.Parse(time.RFC3339, lastCreatedAt)
	if err != nil {
		return false
	}
	for _, it := range items {
		if t, err := time.Parse(time.RFC3339, it.Event.CreatedAt); err == nil && !t.After(last) {
			return true
		}
	}
	return false
}

// reachedSince はページ内に since 以前のイベントが含まれるかを返す(純関数)。
// Events API は新しい順に返すので、1件でも含まれていればそれ以上遡る必要はない。
func reachedSince(items []feedItem, since time.Time) bool {
	for _, it := range items {
		t, err := time.Parse(time.RFC3339, it.Event.CreatedAt)
		if err != nil {
			continue
		}
		if !t.After(since) {
			return true
		}
	}
	return false
}

func fetchGitHubFeedPage(ctx context.Context, username string, page int) ([]feedItem, error) {
	clientID := os.Getenv("GITHUB_CLIENT_ID")
	clientSecret := os.Getenv("GITHUB_CLIENT_SECRET")

	reqURL := fmt.Sprintf(
		"%s/users/%s/events/public?per_page=%d&page=%d",
		githubAPIBaseURL, url.PathEscape(username), githubFeedPerPage, page,
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	// GitHub API は User-Agent ヘッダーが無いリクエストを拒否するため必須。
	req.Header.Set("User-Agent", "debug-shrine-sanpaiGo")
	// OAuth Appの資格情報はBasic認証ヘッダーで送る。旧来のクエリパラメータ認証
	// (?client_id=...&client_secret=...)は2021-05-05にGitHub APIから撤廃されており、
	// 付けても単に無視されて未認証(IPごと60req/h)として扱われるため、
	// 認証済みのレート制限(5000req/h)を得るにはヘッダーで送る必要がある。
	// https://docs.github.com/en/rest/overview/authenticating-to-the-rest-api
	if clientID != "" && clientSecret != "" {
		req.SetBasicAuth(clientID, clientSecret)
	}

	resp, err := githubHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	log.Printf(
		"GitHub X-RateLimit-Limit: %s, X-RateLimit-Reset: %s, X-RateLimit-Used: %s",
		resp.Header.Get("X-RateLimit-Limit"), resp.Header.Get("X-RateLimit-Reset"), resp.Header.Get("X-RateLimit-Used"),
	)

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github events api: status %d: %s", resp.StatusCode, string(respBody))
	}

	var raws []json.RawMessage
	if err := json.Unmarshal(respBody, &raws); err != nil {
		return nil, err
	}
	items := make([]feedItem, len(raws))
	for i, r := range raws {
		items[i].Raw = r
		if err := json.Unmarshal(r, &items[i].Event); err != nil {
			return nil, err
		}
	}
	return items, nil
}

type sanpaiRequestBody struct {
	GithubID   string `json:"github_id"`
	ScreenName string `json:"screen_name"`
}

func sanpaiHandler(w http.ResponseWriter, r *http.Request) {
	setCORSHeaders(w, r)
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Methods", "POST,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type,Authorization")
		w.WriteHeader(http.StatusNoContent)
		return
	}

	ctx := r.Context()

	// Node版はExpressのbody-parserがルートハンドラ本体(メソッドチェックや
	// 認証チェックより前)でリクエストボディをパースするため、不正なJSONの
	// 場合はそれらに到達する前に400を返す。Go版もその順序を揃える。
	var body sanpaiRequestBody
	if err := decodeJSONBody(r, &body); err != nil {
		log.Printf("sanpai: decodeJSONBody error: %v", err)
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "failed"})
		return
	}

	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusOK, map[string]string{"status": "failed"})
		return
	}

	token, ok := extractBearerToken(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "authorization missing."})
		return
	}

	authClient, err := getFirebaseAuthClient(ctx)
	if err != nil {
		log.Printf("sanpai: getFirebaseAuthClient error: %v", err)
		writeJSON(w, http.StatusOK, map[string]string{"status": "missing server error."})
		return
	}
	if _, err := authClient.VerifyIDToken(ctx, token); err != nil {
		log.Printf("sanpai: VerifyIDToken error: %v", err)
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "authorization missing."})
		return
	}

	if body.GithubID == "" || body.ScreenName == "" {
		writeJSON(w, http.StatusOK, map[string]string{"status": "failed parameter"})
		return
	}

	client, err := getFirestoreClient(ctx)
	if err != nil {
		log.Printf("sanpai: getFirestoreClient error: %v", err)
		writeJSON(w, http.StatusOK, map[string]string{"status": "missing server error."})
		return
	}

	if err := runSanpai(ctx, w, client, body); err != nil {
		log.Printf("sanpai: transaction failure: %v", err)
		writeJSON(w, http.StatusOK, map[string]string{"status": "missing server error."})
	}
}

func extractBearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return "", false
	}
	const prefix = "Bearer "
	if !strings.HasPrefix(h, prefix) {
		return "", false
	}
	return strings.TrimPrefix(h, prefix), true
}

// sanpaiUserDocument は users/{id} ドキュメントのうち sanpai が参照するフィールド。
//
// status キャッシュ(status フィールド)は意図的にこの struct に含めない。
// 旧バージョンのキャッシュはフィールドの型が現行の firestoreStatus と一致しない場合があり
// (詳細は decodeCurrentStatusCache 参照)、ドキュメント全体を一括デコードすると型不一致で
// デコード全体が失敗して参拝処理全体が中断してしまう。status は decodeCurrentStatusCache で
// 個別に(現行バージョン時のみ)デコードする。
type sanpaiUserDocument struct {
	DisplayName           string    `firestore:"display_name"`
	ScreenName            string    `firestore:"screen_name"`
	ImagePath             string    `firestore:"image_path"`
	Exp                   int64     `firestore:"exp"`
	LastSanpai            time.Time `firestore:"last_sanpai"`
	LastActivityCreatedAt string    `firestore:"last_activity_created_at"`
	StatusVersion         int64     `firestore:"status_version"`
}

// runSanpai は参拝処理の本体。エラーを返した場合は呼び出し元で
// "missing server error." として応答する(Node版の外側try/catchに相当)。
// 正常系(failed/expire/noaction/successいずれも)のレスポンス送信はこの関数内で完結する。
func runSanpai(ctx context.Context, w http.ResponseWriter, client *firestore.Client, body sanpaiRequestBody) error {
	cfg := loadSanpaiConfig()
	userRef := client.Collection("users").Doc(body.GithubID)

	userSnap, err := userRef.Get(ctx)
	if err != nil {
		if grpcstatus.Code(err) == codes.NotFound {
			writeJSON(w, http.StatusOK, map[string]string{"status": "failed", "message": "not registered"})
			return nil
		}
		return err
	}

	var userData sanpaiUserDocument
	if err := userSnap.DataTo(&userData); err != nil {
		return err
	}

	// status キャッシュは現行バージョンのときだけ厳密デコードする(旧フォーマットは
	// 触らず下の全件再計算で作り直す。詳細は decodeCurrentStatusCache 参照)。
	cachedStatus, err := decodeCurrentStatusCache(userSnap, userData.StatusVersion)
	if err != nil {
		return err
	}

	hasLastSanpai := !userData.LastSanpai.IsZero()

	if hasLastSanpai {
		// Node版は Firestore Timestamp の整数秒(.seconds、ナノ秒切り捨て)同士を比較するため、
		// Go側も time.Time の丸め込みではなく Unix()(整数秒)で揃える。
		nextAvailable := userData.LastSanpai.Unix() + int64(cfg.NextTime)
		if now := time.Now().Unix(); nextAvailable > now {
			// next_time はクールダウン全体の秒数(Node版互換)。画面の残り時間表示には remaining_seconds を使う
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"status":            "expire",
				"add_exp":           0,
				"next_time":         cfg.NextTime,
				"remaining_seconds": nextAvailable - now,
			})
			return nil
		}
	}

	// 前回の参拝時刻。ここまで遡って取得し、ここより新しいイベントだけを集計する。
	var since time.Time
	if hasLastSanpai {
		since = userData.LastSanpai
	} else {
		since, _ = time.Parse(time.RFC3339, "2008-04-01T00:00:00Z")
	}

	// GitHub の公開イベントは反映が遅れる(公式に 30 秒〜6 時間)。前回の参拝の時点で
	// まだ見えていなかったイベントは、created_at が前回の参拝より前なので、
	// 「前回より後」だけを数えると永久に取りこぼした。前回の参拝の sanpaiLookback 前
	// から読み、その重なりの分は保存済み(github_activities のドキュメント ID)を飛ばす。
	fetchSince := since
	if hasLastSanpai {
		fetchSince = since.Add(-sanpaiLookback)
	}
	feed, err := fetchGitHubFeed(ctx, userData.ScreenName, fetchSince)
	if err != nil {
		// Node版はGitHub取得失敗時に例外化し外側catchで "missing server error." になる。
		return err
	}

	splited, err := newFeedItems(ctx, client, userRef, feed, since, fetchSince)
	if err != nil {
		return err
	}

	addExp, bonus := computeAddExp(cfg.AddPoint, splited)

	if len(splited) == 0 {
		writeJSON(w, http.StatusOK, map[string]interface{}{"status": "noaction", "add_exp": 0})
		return nil
	}

	// アクティビティ反映
	// Firestore のバッチは1回あたり500件までなので分割して書く。
	// 1ページ(100件)しか取っていなかった頃は上限に当たりようがなかったが、
	// 300件まで遡るようになった(#239)ので余裕が減っている。ページ数を増やしても
	// ここが破綻しないよう、件数に依らない形にしておく。
	activityColl := userRef.Collection("github_activities")
	for start := 0; start < len(splited); start += firestoreBatchMaxWrites {
		end := start + firestoreBatchMaxWrites
		if end > len(splited) {
			end = len(splited)
		}
		batch := client.Batch()
		for _, it := range splited[start:end] {
			docRef := activityColl.Doc(it.Event.ID)
			batch.Set(docRef, map[string]interface{}{
				"id":         it.Event.ID,
				"type":       it.Event.Type,
				"created_at": it.Event.CreatedAt,
				"raw":        string(it.Raw),
			})
		}
		if _, err := batch.Commit(ctx); err != nil {
			return err
		}
	}

	// Node版の期間限定ボーナス(get_bonus_mag: 2022/1/1〜1/3 は3倍)は移植せず、
	// 代わりにイベントの日付ごとの倍率(ボーナスタイム)を computeAddExp で
	// 加点に反映している。msg はその内訳(詳細は docs/backend.md 参照)。

	// 参拝可能時間のロックのため last_sanpai を先に確定させる
	// (exp/status は計算後の下の update でまとめて反映する)
	if _, err := userRef.Update(ctx, []firestore.Update{
		{Path: "last_sanpai", Value: firestore.ServerTimestamp},
	}); err != nil {
		return err
	}

	if _, _, err := userRef.Collection("sanpai_logs").Add(ctx, map[string]interface{}{
		"add_point":   addExp,
		"bonus_point": bonus.BonusPoint,
		"timestamp":   firestore.ServerTimestamp,
	}); err != nil {
		return err
	}

	newExp := int(userData.Exp) + addExp

	activities := make([]performance.Activity, len(splited))
	for i, it := range splited {
		activities[i] = performance.Activity{Type: it.Event.Type, CreatedAt: it.Event.CreatedAt, Payload: it.Event.Payload}
	}

	var rawUserData performance.RawUserData
	var lastActivityCreatedAt string
	// battleBase はこの参拝で伸びた分を測る基準(増分パスで基準にしたキャッシュの合計)。
	// 全件再計算パスでは基準が無いので incrementalBase を false にする。
	// 詳細は battleGain のコメントを参照。
	battleBase := 0
	incrementalBase := false
	// 遅れて出てきたイベントが累積済みの最大時刻より前にあると、増分計算の前提
	// (新着は累積分より後)が崩れる(すばやさ・たいりょくの間隔の計算がずれる)。
	// その時は全件から計算し直す(遅れて出た時だけなので、読み取りは増えにくい)。
	late := hasLateItem(splited, userData.LastActivityCreatedAt)
	if !late && statusCacheIsCurrent(cachedStatus, userData.StatusVersion) && userData.LastActivityCreatedAt != "" {
		// 保存済みステータスに新着分だけを加算(全件再集計しない)。
		// splited は「created_at > last_sanpai」で抽出した未集計イベントのみ、
		// last_activity_created_at は累積済みイベントの最大時刻であり、
		// ComputePerformanceIncrement の不変条件(新着は累積分より後)を満たす。
		//
		// status_version が古いキャッシュ(旧ロジックで計算)を基準に増分すると
		// 過去分の誤りを現行バージョンとして固定化してしまうため、その場合は
		// この分岐に入らず下の全件再計算パスに落として基準ごと作り直す。
		baseUserData := performance.RawUserDataFromStatus(fromFirestoreStatus(*cachedStatus).FormattedPerformance, userData.ScreenName)
		inc := performance.ComputePerformanceIncrement(baseUserData, activities, userData.LastActivityCreatedAt)
		rawUserData = inc.UserData
		lastActivityCreatedAt = inc.LastCreatedAt
		battleBase = battleTotal(baseUserData)
		incrementalBase = true
	} else {
		// 初回(status未保存)は全アクティビティから計算し、増分計算の基準を初期化する
		allActivities, err := loadActivities(ctx, userRef)
		if err != nil {
			return err
		}
		rawUserData = performance.UserPerformance(allActivities, userData.ScreenName)
		lastActivityCreatedAt = performance.LatestActivityCreatedAt(allActivities)
	}

	// この参拝で伸びたせんとうりょく。期間ランキングはこのログの合計で作るので、
	// 「参拝で稼いだ量」だけを記録する必要がある(battle_logs.go 参照)。
	//
	// 全件再計算パスでは、キャッシュとの差はキャッシュの誤りの訂正や、過去の全活動を
	// 初めて集計した分まで含んでしまう。そこでゼロ基準に今回の新着イベントだけを渡し、
	// 新着イベント自身の寄与を測る。累積分との境界ペアの寄与は基準が無いので拾えないが、
	// 誤った大きな値を記録するよりよい。
	battleGain := 0
	if incrementalBase {
		battleGain = battleTotal(rawUserData) - battleBase
	} else {
		battleGain = battleTotal(performance.ComputePerformanceIncrement(
			performance.RawUserData{User: userData.ScreenName}, activities, "").UserData)
	}

	formatted := performance.UserFormattedPerformance(rawUserData, performance.AppendData{
		Exp: newExp,
		User: performance.UserInfo{
			DisplayName:     userData.DisplayName,
			ScreenName:      userData.ScreenName,
			GithubImagePath: userData.ImagePath,
		},
	})

	if _, err := userRef.Update(ctx, []firestore.Update{
		{Path: "last_sanpai", Value: firestore.ServerTimestamp},
		{Path: "exp", Value: firestore.Increment(addExp)},
		{Path: "status", Value: toFirestoreStatus(formatted, "")},
		{Path: "status_version", Value: performance.StatusLogicVersion},
		{Path: "last_activity_created_at", Value: lastActivityCreatedAt},
	}); err != nil {
		return err
	}

	if err := appendBattleLog(ctx, userRef, battleGain); err != nil {
		return err
	}

	// 参拝による変化(before/after)を算出してフロントの変化表示に渡す。
	// 参拝前の戦闘力は、旧フォーマットのキャッシュからも取得できるよう status.total を
	// 型に寛容に読み取る(Node版 power_before と同じ扱い)。
	powerBefore := statusTotalFromSnapshot(userSnap)
	pointsBefore := int(userData.Exp)
	levelBefore := performance.GetLevel(powerBefore)

	updatedRepos := map[string]struct{}{}
	for _, it := range splited {
		if it.Event.Repo.Name != "" {
			updatedRepos[it.Event.Repo.Name] = struct{}{}
		}
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":             "success",
		"add_exp":            addExp,
		"level":              formatted.Level,
		"exp":                formatted.Points,
		"next_exp":           formatted.NextExp,
		"msg":                buildBonusMsg(bonus),
		"points_before":      pointsBefore,
		"points_after":       formatted.Points,
		"power_before":       powerBefore,
		"power_after":        formatted.Total,
		"level_before":       levelBefore,
		"level_after":        formatted.Level,
		"updated_repo_count": len(updatedRepos),
		"action_count":       len(splited),
		"next_time":          cfg.NextTime,
	})
	return nil
}
