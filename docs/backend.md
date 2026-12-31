# backend

## ログイン時
firebase.auth.onOperation ?
- ログイン時に最終更新更新
- Githubのデータをfirebase.firestoreに更新
    - 更新中はAPI`activities`の`github_update`が1

## アカウント作成時
firebase.auth.onCreate

- firebase.firestoreにユーザーページ用のデータを書き込み

## `/update`
GitHubのアクティビティを取得して更新

## `/activities`
ユーザーのアクティビティを返答  
更新中なら更新中とする

## `/mypage`
ユーザー自身のページ  
称号などユーザーが編集するデータとか?

## `sanpai` レスポンスの変化情報

参拝結果画面で「変化」を表示するため、`sanpai` 成功時のレスポンスに以下を含める。

- `points_before` / `points_after` … ポイント(経験値)の参拝前後
- `power_before` / `power_after` … 戦闘力(status.total)の参拝前後
- `level_before` / `level_after` … レベルの参拝前後(いずれも戦闘力から `get_level` で算出)
- `updated_repo_count` … 今回の参拝で更新したリポジトリ数(新着アクティビティの distinct repo)
- `action_count` … 今回のアクション数(新着アクティビティの総件数。ポイント算出の元と同じ)
  - GitHub Events API は 2025-10-07 に PushEvent payload から `commits` / `size` を
    削除しコミット数が取得できないため、event 種別を問わない新着件数を用いる。

`expire` / `noaction` 時はこれらの変化情報は含まない。

## 能力解析キャッシュ (`userData.status`)

マイページ／プロフィール表示は `status` エンドポイントを呼ぶ。解析結果は
`userData.status` に保存され、存在すればそれを即返却する(高速)。未保存の場合のみ
`github_activities` を全件読み込んで `user_performance` でフル再計算し、結果を保存する
(重い同期処理)。`sanpai` 成功時にも `status` と `last_activity_created_at` を更新する。

### `IssuesEvent` 加点バグの修正(Go移植に合わせて Node版も修正)

能力解析(`performance.js` / `internal/performance`)の `IssuesEvent` の加点は、
移植前は `switch (item.payload)` のように payload そのものを文字列
"opened"/"closed" と比較していた。しかし GitHub Events API の `payload` は
オブジェクトで、開閉種別は `payload.action`("opened"/"closed"/"reopened"/
"labeled"/... の文字列)に入る(公式ドキュメント API version 2022-11-28、
および実データで確認済み)。このため比較は決して一致せず、**Issue のオープン
(intelligence+3)・クローズ(defence+5)が一度も加点されていなかった**。

移植を機に `payload.action` を参照するよう Go/Node 両実装を修正した。影響として、
Issue 活動のあるユーザーは intelligence/defence/total(戦闘力・ランキング)が
本来の値に増える。既にキャッシュ済みの `status` は下記 `status_version` の仕組みで
自動的に再計算される(データ破壊はしない)。

### 解析ロジックのバージョン管理と自己修復キャッシュ (`status_version`)

上記のように `performance` の計算ロジックを修正すると、修正前に保存された `status`
キャッシュは古い(誤った)値のまま残る。これを再計算なしに放置すると誤った戦闘力・
ランキングが表示され続けるため、キャッシュにロジックのバージョン印を持たせて自己修復する。

- 計算ロジックのバージョンを定数として持つ:
  Go は `performance.StatusLogicVersion`、Node は `performance.js` の `STATUS_LOGIC_VERSION`
  (両者は必ず一致させる)。**計算式を変えたら必ずインクリメントする。**
  現在は `1`(`IssuesEvent` 修正を含むロジック)。
- `status` を書き込む処理(`status`/`sanpai`/`statusCacheBackfill`/`userOGP`。
  Go版は `statusGo`/`sanpaiGo`/`statusCacheBackfillGo`/`userOGPGo`)は
  同時にユーザードキュメントのトップレベル `status_version` に現行バージョンを刻む。
  `status` オブジェクト自体には含めない(API レスポンス形状は不変)。
- キャッシュを使うか再計算するかの判定は全経路で共通ヘルパで行う
  (Go: `statusCacheIsCurrent`、Node: `status_cache_is_current`)。
  `status` が存在し **かつ** `status_version >= 現行バージョン` のときのみキャッシュを再利用し、
  それ以外(未保存、または `status_version` が古い=フィールドが無く 0/undefined 扱い)は
  フル再計算して現行バージョンを刻んで書き戻す。
- `sanpai` の増分計算は基準キャッシュが現行バージョンのときだけ行う。古いバージョンの
  キャッシュを基準に増分すると過去分の誤りを「現行バージョン」として固定化してしまうため、
  その場合は増分せず全件再計算して基準ごと作り直す。
- 結果として、修正前の旧キャッシュは①参拝(`sanpai`)時、②マイページ/OGP 表示時、
  ③`statusCacheBackfill`(直近半年アクティブなユーザーを1実行10件ずつ)で順次
  再計算され、破壊的操作(キャッシュ全削除など)なしに正しい値へ収束する。

#### 旧フォーマットの `status` キャッシュのデコード(Go版の注意点)

Go版(`sanpaiGo`/`statusGo`/`userOGPGo`/`statusCacheBackfillGo`)はユーザードキュメントを
struct へ `DataTo` でデコードするが、**`status`(キャッシュ)を struct に含めて一括デコード
してはならない**。旧バージョンの `status` は現行の Go struct(`firestoreStatus`)と
フィールドの型が一致しないことがある(代表例: 旧 `status.user` はオブジェクトではなく
ユーザー名の**文字列**。他にトップレベル `exp` が小数、`status.last_sanpai` が Timestamp 等)。
`DataTo` はドキュメント全体を一度にデコードするため、`status` を struct に含めると
この型不一致でデコード**全体**が失敗し、`status` を参照しない再計算経路まで巻き添えで落ちる。

- 影響(修正前): 旧キャッシュを持つ移行ユーザーは
  - 参拝時に `runSanpai` 冒頭の `DataTo` が失敗 → `sanpai` が `missing server error`(HTTP 200・
    `add_exp` 無し)を返し、フロントの共有テキストが「参拝して、**undefined**ポイント獲得しました」に
    なる/結果が表示されない。
  - マイページ/OGP(`statusGo`/`userOGPGo`)も同じ `DataTo` で 500。
  - **自己修復役の `statusCacheBackfillGo` 自身が、走査中の最初の旧ユーザーで `DataTo` が失敗して
    ジョブ全体が中断**し、以降のユーザーが永久に修復されず不具合が固定化する。
- 対策(根本対応): 各 struct から `status` フィールドを外し、`status` は
  `decodeCurrentStatusCache(snapshot, status_version)` で**現行バージョンのときだけ**
  厳密デコードする。旧バージョン(または未設定)のときはデコードせず `nil` を返し、
  呼び出し側は「有効なキャッシュ無し」とみなして必ず全件再計算する(＝上記の自己修復に乗る)。
  現行バージョンのキャッシュは必ず Go が現行フォーマットで書いたものなので型不一致は起きない。
- 参拝結果の before/after 表示に使う参拝前の戦闘力(`power_before`)は、旧フォーマットの
  キャッシュからも取得できるよう `status.total` だけを型に寛容に読み取る
  (`statusTotalFromSnapshot`。Node版 `power_before = userData.status ? userData.status.total : 0`
  と同じ扱い)。
- なお `rankingUpdateGo`/`rankingCacheGo` は `status.total` のみを持つ狭い struct で
  デコードしており、旧フォーマットの `status.user` 等の影響を受けない(対策不要)。

### `statusCacheBackfill` (スケジュール関数)

過去に参拝済み(`last_sanpai` あり)だが解析キャッシュ(`status`)が未保存のレガシー
ユーザーは、マイページ初回表示でフル再計算が走り遅くなる。これを事前解消するための
スケジュール関数。

- 対象: 直近半年以内に `last_sanpai`(参拝=活動)があり、かつ `status` が未保存
  **または `status_version` が現行より古い**ユーザー
  (`where("last_sanpai", ">=", 半年前)` で休眠ユーザーを除外し全件走査も回避)
- 1 実行あたり最大 `MAX_PER_RUN` 件まで処理(タイムアウト回避のため上限あり)
- 各対象ユーザーの解析を `status` エンドポイント／`sanpai` と同一ロジックで計算し、
  `status`・`status_version`・`last_activity_created_at` を追記更新する(既存データは削除しない)
- 冪等。全ユーザーが現行バージョンで埋まった後はスキップのみで何もしない

## Node版 Cloud Functions の撤去(Go全面移行の完了)

すべてのエンドポイント/スケジュール関数が Go(gen2 Cloud Run functions)へ移植され、
フロントエンドの `$axios` 呼び出しと `firebase.json` の hosting rewrite(`/u/*` → `ogpRewriteGo`)も
Go 版のみを参照するようになったため、**旧 Node 実装(`app/functions/index.js`)を撤去した**。

- `app/functions/index.js` は関数を一切 export しない(移植済みを示すコメントのみ)。
  これにより `firebase deploy` 実行時、既存の旧 Node 関数(status/sanpai/register/ranking/
  userOGP/ogpRewrite とスケジュール4本)は prune(削除)される。
- Go 版(gcloud で個別デプロイした gen2 関数)は firebase の管理対象外のため prune されない。
- 旧 Node 実装のソースは git 履歴に保全されており、必要になれば復元できる。
- 撤去は「dev で prune → 動作確認 → 本番」の順で反映する。

## `status` エンドポイントのGo移植 (`statusGo`)

マイページ表示のレイテンシーをさらに削減するため、`status` エンドポイントを
Go(Cloud Run functions)で再実装し、`statusGo` という別関数名でデプロイしている
(実装は `app/functions-go/`、設計の詳細は同ディレクトリの README を参照)。

- Go は Node.js よりコールドスタートが大幅に短い(目安: Go 100〜300ms
  vs Node.js 300〜800ms)。解析キャッシュ導入でウォーム時のレイテンシーは
  既に改善済みだが、コールドスタート自体はランタイム由来のオーバーヘッドが
  残るため、まずこの `status` エンドポイントから移植した。
- `firebase-functions` SDK自体はGoを未サポートのため、Firebase Functionsとは
  別に `gcloud functions deploy --gen2 --runtime=go125` で同一GCPプロジェクトに
  直接デプロイしている(CI: `.github/workflows/dev-deploy.yml`)。
- 既存の `status`(Node)とは意図的に別関数として共存させ、フロントエンドの
  呼び出し先切替タイミングを制御できるようにしている(切替・Node側削除は
  別途提案のうえ実施)。
- Node版との入出力の等価性は、Firestoreエミュレータに同一データを投入し、
  両ハンドラの応答を比較して確認済み。

### 遅れて出てくる GitHub の公開イベント(sanpaiGo)

GitHub の公開イベント(`/users/{name}/events/public`)は反映が遅れる(公式に 30 秒〜6 時間)。
以前は「前回の参拝より後に起きたイベント」だけを数えていたので、前回の参拝の時点でまだ見えて
いなかったイベントは永久に取りこぼした(組織のリポジトリの活動が数えられていない、という報告)。
今は前回の参拝の 24 時間前(`sanpaiLookback`)から読み、重なりの分は保存済み
(`github_activities` に同じイベント ID がある)を飛ばす(`newFeedItems`)。遅れて出てきた
イベントが累積済みの最大時刻(`last_activity_created_at`)より前にある時は、増分計算の前提
(新着は累積分より後)が崩れるので、能力値は全件から計算し直す(`hasLateItem`)。
直す前に取りこぼした分は戻らない。

### `status` レスポンスの `last_sanpai` の扱い(Go/Node両方)

`status` レスポンスの `last_sanpai` は、**キャッシュ利用/フル再計算のどちらの経路でも**
ユーザードキュメントのトップレベル `last_sanpai`(Timestamp)から生成する
(`YYYY年MM月DD日 HH:mm`)。`last_sanpai` が未設定(ゼロ値/`undefined`)のときだけ
「参拝していないようです」を返す。

- 未設定ユーザー(一度も参拝せずプロフィールを表示した場合など)に対して、移植前のNode版は
  `undefined.toDate()` を呼び出して例外になるバグがあった。これは Go版・Node版の両方で
  ガードして「参拝していないようです」を返すよう修正済み(クラッシュしない)。
- 以前はフル再計算経路のみ `last_sanpai` を固定文字列「参拝していないようです」にしていたため、
  **`status_version` 導入直後の既存(参拝済み)ユーザーは初回表示で必ずフル再計算経路を通り、
  参拝済みでも「参拝していないようです」と誤表示される**回帰があった(2回目以降は
  キャッシュ経路になり正しく表示)。フル再計算経路でもトップレベル `last_sanpai` から
  生成するよう両版を修正し、初回から正しい参拝日時を返す。

## `sanpai` エンドポイントのGo移植 (`sanpaiGo`)

参拝処理(書き込み系のメインエンドポイント)についても `statusGo` と同じ方針で
Go(Cloud Run functions)に移植し、`sanpaiGo` という別関数名でデプロイしている
(実装は `app/functions-go/sanpai.go`)。挙動はNode版(`exports.sanpai`)と同一にする
ことを優先し、独自の改善は入れていない。

- Firebase IDトークンの検証には Firebase Admin Go SDK
  (`firebase.google.com/go/v4/auth`)を使用する。`firebase-functions` の
  `functions.config()` はGo未対応のため使えず、GitHub OAuth Appの
  `client_id`/`client_secret` はデプロイ時に環境変数(`GITHUB_CLIENT_ID` /
  `GITHUB_CLIENT_SECRET`)として注入する。値自体は新規のGitHub Secretsを
  増やさず、CI(`.github/workflows/dev-deploy.yml`)が
  `firebase functions:config:get github` で既存の設定値を取得し、
  ログに出さないよう `::add-mask::` でマスクした上で
  `gcloud functions deploy --set-env-vars` に渡している。
- 参拝のクールダウン時間(Node版 `sanpai.next_time`: prod 300秒 / dev 60秒)も
  同様にプロジェクトIDでの分岐ではなく、環境変数 `SANPAI_NEXT_TIME_SECONDS` で
  デプロイ時に明示的に指定する(dev: 60。prod移植時は300を設定すること)。
- 増分計算(`compute_performance_increment`)・`raw_user_data_from_status`・
  `latest_activity_created_at` は `app/functions-go/internal/performance/` に
  Node版と同一ロジックとしてポート済み。全件計算と増分計算が一致することは
  プロパティテスト(`performance_test.go` の `TestIncrementEqualsFullCalculation_*`、
  各2000/1000ケースをランダム生成して検証)で確認している。
- Firestoreへの書き込み(アクティビティのバッチ登録、`sanpai_logs` 追記、
  `last_sanpai`/`exp`/`status`/`last_activity_created_at` の更新)は、Firestore
  エミュレータ + モックGitHub APIサーバーを使ったGoテスト(`sanpai_test.go`。
  ローカルでは `FIRESTORE_EMULATOR_HOST` 未設定時は自動スキップされるが、
  CIでは `firebase emulators:exec` でFirestoreエミュレータを起動した状態で
  `go test ./...` を実行しているためスキップされず検証される)で、
  初回参拝・増分参拝・クールダウン中・新着なし・未登録の各分岐を確認済み。

### 既知の挙動(Node側からそのまま引き継いだ、あえて修正していない点)

- **参拝可能ユーザーのなりすまし**: `sanpai` はFirebase IDトークンを検証するが、
  トークンの `uid` とリクエストボディの `github_id`/`screen_name` が一致するかは
  Node版・Go版いずれもチェックしていない(有効なトークンさえあれば理論上は
  任意の`github_id`を指定できてしまう、既存の設計)。本移植のスコープ外につき
  修正していない。
- **`exp` 表示キャッシュの非原子性**: `exp` フィールド自体は
  `FieldValue.increment`(Go: `firestore.Increment`)で原子的に更新するが、
  キャッシュ用の `status.points` はハンドラ内で読み取った古い `exp` に
  加算した値を使っており、同一ユーザーからの並行リクエストがあると理論上
  わずかにズレ得る(Node版に元からある非トランザクションな実装をそのまま
  踏襲。修正しない)。
- **GitHub取得失敗時のレスポンス**: GitHub Events APIの取得に失敗した場合、
  Node版は例外を握りつぶした `undefined` を後続処理に渡した結果、外側の
  try/catchで `{"status":"missing server error."}` になる。Go版もこの場合に
  同じレスポンスを返すよう実装している(意図的な仕様ではなく結果的な挙動の
  踏襲)。
- **リクエストボディが不正なJSONの場合のステータスコード**: Node版は
  Expressのbody-parserがルートハンドラ本体(メソッド判定・認証チェックより
  前)で不正なJSONを検出し`400`を返す。Go版も`decodeJSONBody`ヘルパーで
  同じ順序(メソッド判定・認証チェックより前)にボディをパースし、失敗時に
  `400`を返すことで挙動を揃えている(空ボディの場合はエラーにせず`{}`相当
  として扱う点もExpressのbody-parserと同じ)。

### ボーナスタイム

土日・祝日・年末年始・4/28(よつやの日)の GitHub の活動に、ぽいんとの上乗せを付ける
(`computeAddExp`、`app/functions-go/sanpai.go`)。判定は参拝した時刻ではなく、
**各イベントの `created_at` を JST で日付にしたもの**で行う(いつ参拝しても同じ点になる)。

```
mag(day) = 4 (4/28) > 3 (12/29〜1/3) > 2 (土日・祝日) > 1     ※ max、掛け合わせない
rb_i     = 0 (対象外) / 1 (bonusBranches に一致) / 2 (428lab/* かつ day_i が 4/28)
addExp   = 1 + floor(Σ mag(day_i) / 5) + Σ rb_i
```

- 参拝1回の基礎点 `1` は日付に紐付かないので倍率をかけない。
- すべて平日なら従来の式 `1 + floor(n/5) + b` と一致する。
- 暦の判定は `app/functions-go/bonus_calendar.go`。祝日は内閣府の CSV を UTF-8 に
  変換して `app/functions-go/holidays/holidays_jp.csv` に同梱している(振替休日・
  国民の休日を含む)。**毎年2月頃(翌年分の公開後)に翌年分を CSV に追記する**
  (手順は `app/functions-go/README.md`)。当年分が無いと
  `TestJPHolidays_CoverCurrentYear` が落ちる。
- 参拝結果の `msg` に内訳を出す。書式は固定順・`/` 区切りで、0件の項は出さない。
  何も該当しなければ空文字。
  例: `ボーナスタイム: よつやの日 ×4 2件 / 年末年始 ×3 1件 / 土日・祝日 ×2 3件 / 428lab ×2 2件`
- `users/{id}/sanpai_logs` に `bonus_point`(`add_point` のうちボーナス由来の増分 =
  addExp − 従来の式の値)を記録する。ランキングは従来どおり `add_point` だけを見る。
- Node版の期間限定ボーナス(`get_bonus_mag`: 2022/1/1〜1/3 は3倍)は移植していない。

## `ranking` エンドポイントのGo移植 (`rankingGo`)

ランキング表示(`app/functions-go/ranking.go`)をNode版(`exports.ranking`)と
同一の入出力になるよう移植している。`cache_data/ranking_cache` を読み、上位100件と
(指定があれば)自分の順位を返す。

- `latest_update` は Node版が Firestore の `Timestamp` オブジェクトをそのまま
  `response.json()` した際の `{"_seconds":..., "_nanoseconds":...}` という形状を
  再現している(`@google-cloud/firestore` の `Timestamp` は `toJSON` を実装して
  おらず、プライベートでない `_seconds`/`_nanoseconds` フィールドがそのまま
  シリアライズされるため)。フロントエンド(`web/components/ranking.vue`)は
  現状この値を表示に使っていない。
- `screen_name` 未指定、または指定した `screen_name` がランキングに存在しない
  場合は、Node版と同様に `my_rank` キー自体をレスポンスに含めない
  (`omitempty`)。
- `cache_data/ranking_cache` が未作成の場合(`rankingUpdate` スケジュール関数が
  一度も実行されていない状態)、Node版はここで例外化する処理を特にcatchして
  いないため、Go版も同様に internal error(500)として扱う。ドキュメント自体は
  存在するが `ranking` フィールドが欠落している場合も同様に internal error
  として扱う(Node版は`.slice()`呼び出しで例外化するのに対し、Go版が
  `{"ranking":null}`を200で返すと壊れたキャッシュを黙って正常応答してしまう
  ため、あえてエラーとして扱っている)。

### ランキング応答のエッジキャッシュ (`Cache-Control`)

ランキングの元データ `cache_data/ranking_cache` は `rankingUpdateGo`(毎時
`0 * * * *`)が更新するだけで、それ以外では変化しない。にもかかわらず従来は
表示の度に関数実行 → Firestore 読み取りが走っていた。ユーザーが日本、関数と
Firestore が US(`us-central1`)にあるため、この毎回の往復が表示遅延の主因の
一つになっている。そこで応答に `Cache-Control` を付与し、CDN のエッジで
キャッシュさせて関数・Firestore への到達自体を減らす(`setRankingCacheHeaders`)。

- **グローバル応答(`screen_name` 無し)**: 全員共通なので共有キャッシュ可能。
  `public, max-age=60, s-maxage=300, stale-while-revalidate=600`。元データは
  最短でも毎時更新なので、エッジ最大5分の陳腐化は問題ない。トップ画面の
  ランキング埋め込みや未ログイン閲覧という最多経路がここに該当する。
- **個人化応答(`screen_name` 付き)**: `my_rank`(その利用者自身の順位)を
  含むため、共有キャッシュに載せると他人に別人の順位が返る事故になる。
  `private, no-store` としてどの階層にもキャッシュさせない。

エッジで実際にキャッシュさせるにはリクエストが CDN を通る必要がある。現状
フロントは各 Go 関数の直 URL(`API_URL`)を叩いており手前に CDN が無いため、
ランキング取得だけを Firebase Hosting のオリジン経由(`firebase.json` の
`/rankingGo` rewrite → `rankingGo`)に切り替える。フロントは取得先ベース URL
を `rankingBaseUrl`(`RANKING_BASE_URL` → 未設定時は `API_URL` にフォールバック)
から取り、本番では `RANKING_BASE_URL` に Hosting のオリジン(例
`https://d-shrine.jp`)を設定することでエッジキャッシュが有効になる。未設定の
dev/emulator では従来どおり関数を直叩きするため挙動は変わらない
(`Cache-Control` はブラウザキャッシュとしてはそのまま効く)。

## `register` エンドポイントのGo移植 (`registerGo`)

ユーザー登録(`app/functions-go/register.go`)をNode版(`exports.register`)と
同一の入出力になるよう移植している。Firebase IDトークンを検証し、
`users/{github_id}` が無ければ新規作成、あれば `auth_user_uid` の有無に応じて
`updated`/`registered` を返す。

- POST以外のメソッドは Node版と同じく `400 {"status":"missing request"}` を返す
  (`sanpai`/`status` は同じ状況でも既定の200を返すため関数ごとに挙動が異なる点に注意。
  これはNode版に元からある不整合をそのまま踏襲したもの)。

## `ogpRewrite` エンドポイントのGo移植 (`ogpRewriteGo`)

プロフィールページのOGPメタタグ書き換え(`app/functions-go/ogp_rewrite.go`)を
Node版(`exports.ogpRewrite`)と同一の入出力になるよう移植している。Firebase
Hostingの `/u/*` リライト経由で呼ばれ、SPAのビルド済みHTML(`base_url`)を取得して
OGP/Twitterカード用のメタタグを書き換える。

- `base_url`・`GCLOUD_PROJECT` はNode版では `functions.config().func.base_url` /
  `process.env.GCLOUD_PROJECT` から取得しているが、Go版はデプロイ時に
  環境変数 `FUNC_BASE_URL` / `OGP_PROJECT_ID` として明示的に渡す
  (`FUNC_BASE_URL` は `sanpaiGo` のGitHub資格情報と同様、CIが
  `firebase functions:config:get func` から取得する)。
- **既知の挙動(Node側の既存バグをそのまま踏襲)**: リクエストパスに `/u/` を
  含まない場合、Node版は `req_path.match("/u/(.+)")` が `null` を返した後の
  分岐で `null.length` を参照して例外化する(意図せず到達しないコード)。
  Firebase Hostingの `/u/*` リライト経由でのみ呼ばれる前提のため実運用では
  到達しないが、Go版もこの場合は正常系として扱わず internal error(500)を返す。
- `og:image`/`twitter:image` は Go版のOGP画像生成関数 `userOGPGo` を指す
  (下記「`userOGP` エンドポイントのGo移植」参照)。`userOGPGo` は WebP(1200×630)を
  返すため、`og:image` の直後に `og:image:type=image/webp` と
  `og:image:width=1200`/`og:image:height=630` のメタタグを注入している。

## スケジュール関数のGo移植

`rankingUpdate`/`rankingCache`/`statusCacheBackfill`/`scheduledOgpDelete` は
いずれも Pub/Sub(Cloud Scheduler)トリガーで、ユーザーがブラウザで結果を
待つものではないためコールドスタート短縮による体感速度の改善効果は無いが、
実行時間短縮による課金削減とコード基盤の統一を目的にGoへ移植した
(`rankingUpdateGo`/`rankingCacheGo`/`statusCacheBackfillGo`/`scheduledOgpDeleteGo`)。
他のGo移植と同様、Node版とは別関数名・別Pub/Subトピック・別Cloud Schedulerジョブで
完全に独立してデプロイしており、安定稼働を確認してからNode版を停止する。

- **`rankingUpdateGo`**: 全ユーザーを `status.total` 降順で取得し、同点は同順位に
  なるよう順位を付け直して `cache_data/ranking_cache` に書き込む。
  Node版は `orderBy` 済みの配列に対して `sort((a,b)=>b.battlePoint-a.battlePoint)`
  を再度呼んでいるが、`battlePoint`(camelCase)は存在しないフィールド名の
  タイプミスで常に `NaN` を返す比較関数になっており、V8の配列ソートの挙動上
  実質的に無意味な処理(既存のFirestoreクエリ順をそのまま維持するno-op)に
  なっている。Go版はこの無意味な再ソートを行わず、Firestoreクエリの結果順を
  そのまま使う(観測できる出力はNode版と同一)。
  また `orderBy("status.total", ...)` はFirestoreの仕様上、対象フィールドを
  持たないドキュメント(status未計算のユーザー)を自動的に除外するため、
  Node版で起こり得る `.status.total` のundefined参照は発生しない。
- **`rankingCacheGo`**: 全ユーザーのうち `point_ranking/{id}` が未作成のものに
  初期値(`rank:0`)を作成する。Node版は `snapshot.forEach(async (item) => {...})`
  という非同期コールバックをawaitしないfire-and-forgetな実装になっており、
  理論上は全ユーザー分の書き込みが完了する前に関数の実行が終了したとみなされ得る
  (書き込み欠落のリスクがある)。これは意図された仕様ではなく実装上の不備と
  判断し、Go版では各ユーザーの処理を順番に確実に完了させる。書き込まれる
  データの内容自体(既存ユーザーはスキップ、無いユーザーはrank:0で作成)は同一。
- **`statusCacheBackfillGo`**: `status`/`statusGo` と同じ集計ロジック
  (`loadActivities`/`performance.UserPerformance`等)を再利用しており、
  直近6ヶ月以内に参拝したユーザーのうちstatus未計算のものを1回の実行につき
  最大10件だけ計算してキャッシュする、という挙動はNode版と同一。
- **`scheduledOgpDeleteGo`**: Cloud Storageの `ogps/` プレフィックス配下の
  ファイルを全て削除する。Node版は `bucket.deleteFiles({prefix:"ogps/"})` の
  戻り値をawait/returnしておらず、削除失敗時の挙動は実質的に不可視な
  fire-and-forgetになっている(このジョブ自体は1時間毎に再実行される
  冪等なクリーンアップ処理のため実害は無い)。Go版は1ファイルの削除失敗を
  ログに残しつつ他のファイルの削除は継続する(ジョブ全体を失敗させない)。
- デプロイ方法(Pub/Subトリガー・Cloud Scheduler設定)は
  `app/functions-go/README.md` を参照。

## `userOGP` エンドポイントのGo移植 (`userOGPGo`)

OGP画像生成(`app/functions-go/userogp.go` + `internal/ogpimage`)を Go へ移植した
(`userOGPGo`)。Node版(`exports.userOGP` / `createOgp`)は `canvas` + `chartjs-node-canvas`
でベース画像にカードを合成していたが、Goネイティブ実装で再現している。画像描画ロジックは
再利用・単体テストしやすいよう `internal/ogpimage` パッケージに分離している
(パッケージ設計は `app/functions-go/internal/ogpimage/README.md` を参照)。

処理の流れは Node版と同じく「GCSに `ogps/{user}` のキャッシュがあればそのURLへ
リダイレクト、無ければ生成してアップロード後にリダイレクト」。生成時は
`screen_name` で Firestore を検索し、`status`(version判定つき)を解決してから
カードを合成する。

Node版との差分(意図的な改善):

- **アセット同梱**: ベース画像(`base.png`, 2500×1313)と Noto Sans JP フォントを
  `go:embed` でバイナリに同梱。Node版のように実行時にGCSから `base.png` を
  ダウンロードする往復が不要になり高速化する。
- **レーダーチャート**: `chartjs-node-canvas`(外部プロセス)ではなく Goネイティブ
  描画で再現(Chart.jsの radar 設定=5軸・min0/max150・stepSize10・色指定に対応)。
- **表示名/アイコンの取得元**: Node版は GitHub API(`get_user`)から `name`/`avatar_url`
  を取得していたが、Go版は Firestore の `display_name` / `image_path` を使用し、
  GitHub API への往復(レート制限リスク)を排除した。
- **余白クロップ**: 元の `base.png` は上下左右に暗い背景の余白が広く、そのまま
  OGPにするとカード=文字が小さく読みづらい。そこで **元解像度(2500×1313)で
  レンダリング → カード領域(塗り実測bbox+小マージン)を OG比(1200:630)でクロップ
  → 最後に一度だけ 1200×630 へ高品質縮小(CatmullRom)** する。縮小前にクロップ
  することで再拡大による画質劣化を避けつつ、余白除去でカード/文字が相対的に
  大きくなる。カードの外接矩形は `base.png` から実測した定数で、差し替え時は
  再計測が必要(`internal/ogpimage/ogpimage.go` に注記)。
- **出力形式**: PNG → **WebP(可逆VP8L, 純Go `nativewebp`)** に変更しファイルサイズを
  削減。キャッシュオブジェクトは `ogps/{user}.webp`(Content-Type: `image/webp`)。
  なお X(Twitter) は WebP の `og:image` でカードを生成しない場合があるため、
  X対応を優先する場合はエンコーダを差し替えてPNG出力に戻せる(変更は1箇所)。
- キャッシュ運用(`status_version` による自己修復)は `status`/`statusGo` と同一。
- デプロイ設定(メモリ512Mi・タイムアウト60s・`STORAGE_BUCKET_NAME`)は
  `app/functions-go/README.md` / `.github/workflows/dev-deploy.yml` を参照。

### OGP画像のQC

`internal/ogpimage` の `TestWriteQCArtifacts` は環境変数 `OGP_QC_OUT` が指すディレクトリに
サンプルOGP(PNG/WebP)を書き出す。CI(`dev-deploy`)ではこのテストを実行して生成物を
`actions/upload-artifact`(名前 `ogp-sample`)でアーティファクト化し、描画の破綻を
デプロイ前に目視確認できるようにしている。


## おみくじ機能 (`omikujiGo`)

8時間に1回だけ引ける、ITエンジニアあるある系のおみくじ。実装は
`app/functions-go/omikuji.go`(ロジック)と `omikuji_data.go`(文言データ)。

### 抽選はサーバーが決定し、演出は結果に合わせるだけ

物理演出(フロントの Plinko/ピタゴラ風抽選)でボールが落ちた場所で結果を
決めると、8時間制限もレア度も**クライアント任せ=改ざん可能**になる。そのため
**レア度(tier)と具体的な文言はすべて `omikujiGo` が決定**し、フロントの物理演出は
「サーバーが決めた tier のビンへボールが着地するよう誘導する」見た目担当に徹する。

### レア度と抽選

- レア度は7段階(超吉/大吉/中吉/小吉/末吉/凶/大凶)。`tierWeights` の重み付きで抽選する
  (重みは百分率に縛られず、合計は `tierWeightTotal()` で算出。後から調整可)。
- まず tier を重み付き抽選し、その tier の文言プール(全体で100個以上)から1件を一様に選ぶ。
  これにより「物理演出が当てるのは7ビンだけ(誘導が現実的)」「文言は100個以上」を両立する。
- `drawTierByValue(r)` / `pickEntryByValue(tier, r)` は乱数を引数(`r∈[0,1)`)で受け取り、
  テストで分布・網羅を決定的に検証できるようにしている。

### クールダウンと状態取得(peek)

- ユーザードキュメントに `last_omikuji`(引いた時刻)と `omikuji_result`(引いた結果。
  クールダウン中の再表示用)を保存する。参拝(`last_sanpai`)とは独立。
- クールダウン秒数は環境変数 `OMIKUJI_COOLDOWN_SECONDS`(本番=28800=8時間、dev=検証用に
  60秒。未設定時は28800)。
- リクエストボディに `peek:true` を渡すと**抽選せず**現在の状態だけ返す
  (`available` / `cooldown`+前回結果+残り秒)。フロントはページ表示時に peek で状態を取得し、
  「引く」ボタン押下時に peek 無しで実際に抽選する。おみくじには参拝のようなポイント等の
  ゲーム報酬は無く、フレーバー(占い)のみ。

### 引けるかどうかを開く前に伝える

引けるかどうかは**前回いつ引いたか**だけで決まり、それは前回引いた瞬間に確定して
いる。にもかかわらずどこにも覚えていなかったため、「おみくじ」を開くたびに
トークン取得 + `omikujiGo`(peek) の往復(関数がコールドなら数秒)を待たされ、
そのあとで初めて「まだ引けない」と分かっていた。

- `web/utils/omikujiCooldown.js` が**次に引ける時刻と前回の結果**を localStorage に
  持つ(キーに `github_id` を含め、アカウント切替で前の人のものを見せない)。
  純関数で `storage` を注入でき、`web/scripts/test-omikuji-cooldown.js` で検証する。
- **トップページ**: クールダウン中は「次のおみくじまで ◯時間◯分」を出し、
  ボタンを「前回のおみくじ」に変える。引ければ「おみくじを引く」に戻る。
  ここでは**サーバーに問い合わせない**(前回いつ引いたかだけで決まるため)。
- **おみくじページ**: マウント時に保存した状態を読み、**通信を待たずに**
  前回の結果とカウントダウンを出す。peek の応答が来たら上書きする(正はサーバー)。
  クールダウンが明けていて前回の結果だけある場合は、結果を添えてボタンを出す。
- **ヘッダ**: 同じく引けないときは「前回のおみくじ」表記。
- あくまで表示を先出しするだけで、**実際に引けるかは常にサーバーが決める**
  (端末の時計は書き換えられる)。残り時間は8時間(最長のクールダウン)で頭打ち。
  別端末では保存が無いので、従来どおり peek の応答から復元される。
- **問い合わせが終わるまで「引く」は押せない**(`statusChecked`)。保存済みの状態で
  先に画面を出すため、確認前でもボタンが見えている。ここで押せると、演出の最中に
  peek の応答が返って `state` を上書きし、**演出が畳まれて引く前の画面に戻る**
  (リロードされたように見える)。併せて、**その問い合わせより後に演出が始まっていたら
  応答を捨てる**(`sceneCount` の世代で判定)。「今 animating か」で判定してはいけない
  — 演出が結果より先に終わったときの取り直し(`onLanded`)はまだ `animating` のまま
  呼ぶため、それを捨てると演出が閉じずに固まる。演出中にクールダウンが明けたときの
  タイマーも `state` を触らない。

### フロント

- `web/pages/omikuji.vue`(状態管理・API呼び出し)と `web/components/OmikujiResult.vue`
  (レア度別配色の結果カード)。ナビの「おみくじ」はログイン時のみ表示。
- 演出は `web/components/OmikujiScene.vue`(matter.js)。「儀式(ユーザー操作)→
  装置の見せ場(サーバー応答待ち)→ 狐が本命のビンへ着地(結果)」の3幕で、
  抽選の正しさは装置に依存しない(狐の最終着地は `omikujiFox.js` が制御)。

### 演出の装置(からくり)は差し替え式

装置(からくり)は引くたびにランダムに選ばれる(`web/components/omikujiMachines.js`)。
各装置は同じインターフェースを実装したモジュールで、`OmikujiScene` はそれだけを
使って幕を進める。装置固有の座標や操作(鈴の緒を振る、玉を引き絞る)はシーンに
持ち込まない。

| id | 装置 | 儀式 | 見せ場 |
|---|---|---|---|
| `bell` | 鈴の緒(`omikujiMachine.js`) | 房をつかんで左右に振る | 玉が絵馬・水車・ドミノ階段をリレーして狐に直撃 |
| `saisen` | 賽銭落とし(`omikujiSaisen.js`) | 天辺の賽銭を左右に動かし、放す | 賽銭が釘の林と風車の間を跳ねて落ち、斜面を左端の狐まで転がる |
| `amida` | 隠しあみだくじ(`OmikujiAmida.vue`) | 7本の縦線から1本選ぶ | 霞が晴れながら光が選んだ線をたどり、下の端のレア度に着く(狐は出ない) |
| `tube` | おみくじ筒(`OmikujiTube.vue`) | 筒をつまんで上下に振る | 筒をひっくり返すと番号の棒が出て、その番号の引き出しから札が出る(狐は出ない) |
| `pitagora` | 和風ピタゴラ(`OmikujiPitagora.vue`) | 鈴の緒を下に引く | 玉が絵馬ドミノ・鳥居の螺旋・谷越え・鹿威しを駆け抜け、玉の視点(3D)であみだくじを走って結果の門をくぐる(狐は出ない) |
| `pinball` | サイバー弾き盤(`OmikujiPinball.vue`) | 画面を下に引いて、放す | three.js の 3D。発射したらカメラが玉のすぐ後ろについて、バンパー・ランプ・ワープ・磁力などの盤面を駆け回る。フリッパーはタップで動く。最後は盤の下のレールを走ってレア度のポートに入る(狐は出ない) |
| `slingshot` | 弾き玉(`OmikujiSlingshot.vue`) | 御神玉を引き絞り、放す | three.js + cannon-es の 3D。玉の後ろについて飛び、当たる瞬間はスロー。木札と絵馬を積んだ朱の櫓が崩れ、一番手前に落ちた木札が浮き上がって裏返り、レア度が出る。外したら玉が割れて中から木札が出る(狐は出ない) |
| `daruma` | だるま落とし(`OmikujiDaruma.vue`) | タップするたびに木槌で一番下の段を打ち抜く | three.js + cannon-es の 3D。境内の台に胴 5 段と頭。打つ瞬間はカメラが寄ってスロー。頭か胴のどれかにおみくじが潜んでいて、その段を打つと紙のおみくじが飛び出し、開くとレア度が出る(狐は出ない) |

`amida`・`tube`・`pitagora`・`pinball`・`slingshot`・`daruma` は物理の装置(OmikujiScene)ではなく、**演出そのものが結果を見せる種類**。
OmikujiScene(狐がビンを選ぶ)を通らず、それぞれ専用のコンポーネントで動く。ページとの
約束は同じ(props `targetTier`、儀式が済んだら `rang`、見せ終えたら `landed`)。
`omikuji.vue` は `omikujiMachines.isReveal()` が真の種類なら専用のコンポーネントを出す。
いずれも結果が 25 秒届かなければ着地させる(ページは結果が無ければ状態を取り直す。
OmikujiScene の `TIMELINE.failsafeMs` と同じ扱い)。

インターフェース(詳細は `omikujiMachines.js` の冒頭コメント):
`GEO`(論理座標系)/ `FOX`(寝床)/ `HINT`(案内文)/ `TIMELINE`(フォールバック時刻)/
`wakeLabels`(狐を起こすボディ)/ `grabFilter`(指でつまめるもの)/ `build` /
`createRitual`(儀式の完了判定)/ `fallbackRitual`(「うまくできないとき」)/
`onRitualDone` / `nudge`(詰まったときの押し)/ `createSettleDetector`(任意)。

確認用に `?scene=slingshot` `?scene=pitagora` のようにクエリで演出を固定できる。

#### 弾き玉(slingshot)の設計

- ルールと物理は `web/components/omikujiSlingshot.js`(描画なし。Node でも動く。物理は cannon-es を
  `build(CANNON)` で受け取る)、見た目は `slingshotView.js`(three.js)、操作・進行は `OmikujiSlingshot.vue`。
  three.js と cannon-es はこの演出の時だけ動的 import で読む。
- 場面は秋の夕方の境内(石畳の参道・石灯籠・紅葉・鳥居・舞う紅葉)。櫓は朱の柱と黒い梁の 3 階建てで、
  木札 24 枚・絵馬 6 枚、全部で 52 個の箱。積んだだけだと揺れて崩れるので、当たるまで眠らせておく
  (当たった部品が起きて、周りを起こしていく)。起こしたままでも 6 秒で 4cm しか動かないことを確かめる。
- 狙い: スリングショットと同じく、玉は指について動き(引いた向きへ下がる)、放すと引いた向きの逆へ飛ぶ。
  左右で狙う x、下へ引くほど高く、強さで飛ぶ時間(弱い → 山なり)。狙える範囲は櫓より広い
  (x ±3.2・高さ 0.2〜7.4。櫓は幅 ±1.5・高さ 5.7)ので、**外すこともある**。真下へいっぱいに引くと
  櫓のてっぺん辺り(一番自然な引き方で外れない)。上へ外すには、さらに大きく引く。狙う点と飛ぶ時間から
  放物線を解いて放つので、櫓の正面を狙えば必ず当たる。引き絞り中は予測の軌道を点で出す。
  少しも引かずに放した・指が取り消された時は放たない。
- 外れた時(櫓に触れずに後ろへ抜けた・櫓の横の地面に落ちた・狙った時間を 1.2 秒過ぎても当たらない)は、
  玉が地面に落ちて止まってから割れ、中から小さな木札が出て、浮き上がりながら大きくなって裏返る
  (外れる狙いの時はスローなし)。何もしないと玉は 70m 先に落ちて転がり続けたので、外れた後は
  横と上への勢いを空気で失わせ(落ちる速さはそのまま)、地面に着いたら転がりを止める。止まったら
  (遅くても着いて 1.6 秒・外れて 4 秒で)割れる。だいたい櫓の後ろ 15m 以内に落ちる。
  上への勢いが残ると 10m まで上がって鳥居の貫をくぐり抜けたので、上への勢いは強めに消す。
  鳥居の柱と石灯籠は物理にも置き(位置は `TORII`・`LANTERN`。見た目もこれを使う)、玉や部品が通り抜けない。
  灯籠の当たりは台・竿・火袋・笠に合わせた箱の組み合わせ(1 つの大きな箱だと見えない所で跳ね返った)。
  玉を追うカメラは櫓のすぐ後ろでは櫓の上から見下ろし、鳥居は貫の下を通って柱や灯籠からは離れる。
  木札は割れた所の上に出すが、柱・灯籠・櫓のすぐ脇なら重ならない所まで離す。結果を見るカメラは
  木札の正面 4.3m(手前から)。櫓・灯籠・柱で見通しがふさがる時は、少しずつ横へ回った向きから見て、
  木札はカメラの方を向く(灯籠に当たって櫓の真後ろに戻った玉で、木札が櫓の柱に 8 割隠れた)。
  スローは「櫓の正面を狙った時」だけ(実際に当たる範囲に合わせて x ±1.65・高さ 5.6 まで)。
- 物理は 1/240 秒刻み(薄い木札を玉がすり抜けないように)。軽い木札は重い玉に弾かれると 50m 先まで
  飛んで画面から消えたので、部品の速さに上限(7.5m/s)。
- 当たる瞬間はスローモーション(0.2 倍。玉が櫓の 3.2m 手前に来てから当たった 0.5 秒後まで)。
  カメラは 引き絞り(台の後ろ)→ 玉の後ろ → 横から引いて崩れ全体(外れた時は、落ちて転がる玉を追う)
  → 結果の木札の正面。
  木や灯籠はカメラが通る所に置かない(引きの位置が紅葉の中に入って崩れが葉で隠れた)。
- 結果: 当たった時は、崩れが収まったら(2.4 秒以上たって全部止まった、遅くても 4.2 秒)、崩れて動いた木札のうち
  一番手前の 1 枚を選ぶ。浮き上がってカメラの前へ来て回り、結果が届いていれば今の角度から 1 回転以上
  回って表を向く。表のレア度(色の文字に墨の縁)は、表の面がカメラの反対を向いている間に貼り替える。
  結果が 25 秒届かなければ閉じる(ページが取り直す)。どんな場合も放ってから 45 秒で閉じる。
- 動きを減らす設定ではスローと玉の追いかけをしない。WebGL が使えない時は、木札が裏返るだけで見せる。
- ヘッドレス検証は `web/scripts/simulate-omikuji-slingshot.js`。引きの向き × 強さ 105 通りで、当たれば
  結果の木札が選ばれ、外れれば玉が地面の上・境内の中・外れて 4 秒以内に割れること、櫓の正面を狙えば当たること、崩れた部品の数、結果の木札が崩れて動いたものか、部品が飛び散りすぎない・地面に
  めり込まないことを確かめる。放つ前と、起こしただけの櫓が崩れないことも確かめる。櫓の形を触ったら必ず回す。

#### サイバー弾き盤(pinball)の設計

- ルールと物理は `web/components/omikujiPinball.js`(描画なし。Node でも動く)、3D の見た目は
  `pinballView.js`(three.js)、操作・進行・HUD は `OmikujiPinball.vue`。three.js はこの演出が
  選ばれた時だけ動的 import で読む(約 180KB gzip。ほかのページは重くならない)。
  Nuxt 2(webpack 4)は three の新しい書き方を読めないので `build.transpile: ['three']`。
- 物理は自前(玉 1 つ + 動かない壁・円 + 回るフリッパー)。1/480 秒刻みで、速い玉が壁を
  すり抜けない。フリッパーは「前の歩の角度との差」から当たった点の面の速さを出して玉に渡す
  (matter-js では回る板の速さが玉にうまく伝わらない)。
- 流れ: `ready`(引いて放つ)→ `play`(遊ぶ。下の真ん中の「結界」が落ちた玉を打ち返すので落ちない)
  → `finale`(結果が届いていて `PLAY_MIN`=10 秒たったら、結界が開き、フリッパーが下がり、
  バンパーは弾かなくなる)→ `route`(真ん中のシュートに落ちた玉は、盤の下のレールを走って
  本命のポートへ)→ `port`。抽選はサーバー。レールは本命のポートへしか分かれない。
  結界が開いて 7 秒たっても落ちてこなければ、その場からレールで連れて行く(検証では起きない)。
- フリッパーは画面の左右のタップ(キーは ←→ / Z・/ / A・D)で動く。結果は変わらない。
- ギミック: ポップバンパー ×3・スリングショット・ドロップターゲット ×3(全部倒すと ALL DROP)・
  天辺のレーン B/U/G(全部点くと BUG FIXED)・スピナー・インレーンのレーザー・磁力の輪
  (1 秒捕まえて上へ放つ)・左のランプ(宙の坂を玉の視点で駆け上がる)・右のワープ(盤の下の
  光のトンネルを抜けて天辺へ)。結界の打ち返しは、ワープ・ランプ・磁力・バンパーのどれかを
  放物線で狙う(何もしなくても見せ場が回ってくる)。
- 盤面の注意: フリッパーの休みの位置のすぐ下を斜面でふさぎ、真ん中だけ縦のシュートにする
  (下が空いていると、玉がフリッパーの下に潜って盤の外へ出た)。プランジャーで引いた玉が
  一番下の壁より下に出ないこと(出ると、放った玉が壁の裏に当たって下へ落ちた)。
- カメラ: 放つ前は盤面全体。放ったら玉の少し後ろの上から、玉の先の盤面を見下ろす(水平だと
  画面の半分が空)。向きは角度で追い、回る速さに上限(跳ね返った時にベクトルを混ぜると長さが
  0 になってカメラが飛んだ)。盤面では壁の内側に置く。レール(ランプ・トンネル・ポートへの道)の
  上では、レールを少し戻った所から追う(真後ろに引くとトンネルの外に出る)。締めはポートの上へ。
- 玉の光(PointLight)は玉から離して置く。近すぎると照り返しが強すぎて、にじみ(bloom)の
  計算があふれ、画面が真っ黒になった。
- 遅い端末: 最初の 2 秒ほどの平均が 42fps を切ったら、にじみを止めて解像度を下げる。WebGL が
  使えない・途中で失われた時は、上から見た 2D(見取り図と同じ描き方)で続ける。
  動きを減らす設定(prefers-reduced-motion)では玉の視点にせず、盤面全体のまま。
- ヘッドレス検証は `web/scripts/simulate-omikuji-pinball.js`。引き 6 段階 × 操作 4 通り
  (なし・でたらめ・玉が来たら打つ・押しっぱなし)× レア度 7 × シード 3 = 504 本で、必ず本命の
  ポートに入ること、盤面の外へ出ないこと、壁へのめり込み、レーンに落ち戻らないこと、かかる時間と
  ギミックの回数を出す。盤面の形を触ったら必ず回す。

#### 賽銭落とし(saisen)の設計

- 賽銭は放すまで横木の高さに固定し、自重も打ち消す。つまんでいる間は x だけ動かせる
  (範囲は 70〜410。画面の縁に指が当たらないように)。放した瞬間に落とす。
- 床は右の壁ぎわから左の寝床へ下る 1 枚の斜面(台形)。どこから落としても狐に集まる。
- 風車は**一定速度で回し続ける**。自由回転にすると、45 度で止まった十字の上の V 字に
  賽銭が乗って釣り合い、止まった(126 点中 20 点以上)。
- 風車の回る範囲(腕+釘+賽銭1枚ぶん)には釘を置かない。重なると腕が釘をすり抜けて
  見え、腕と釘の間に賽銭が挟まる元にもなる。
- 壁ぎわの釘は、壁との隙間を賽銭(直径 24)が楽に通れる幅にする。25px では賽銭が
  壁と釘の間に挟まった。
- 釘の頂点で釣り合って止まる賽銭は、釘の位置の乱れ・放す瞬間の小さな横速度に加え、
  釘の林の中で 20step 止まったら横へ小突いて先へ進める(630 点中 2 点で必要だった)。
- ヘッドレス検証は `web/scripts/simulate-omikuji-saisen.js`。落とす位置(横木の端から
  端まで 21 点)× シード 6 を掃引し、狐への到達秒数と、儀式前に賽銭が動かないことを確認する。

#### だるま落とし(daruma)の設計

2D(matter-js。木槌の振り子で胴を弾き、頭が転がって狐を起こす)から 3D に作り直した。

- ルールと物理は `web/components/omikujiDaruma.js`(描画なし。Node でも動く。物理は cannon-es を
  `build(CANNON, opts)` で受け取る)、見た目は `darumaView.js`(three.js)、操作・進行は `OmikujiDaruma.vue`。
  three.js と cannon-es はこの演出の時だけ動的 import で読む。境内の模様(空・砂利・石畳・木目・紅葉)は
  弾き玉と共通の `shrineTextures.js`。
- 境内の台に胴 5 段(青・黄・緑・赤・紫)と頭。タップ(またはスペース・Enter)するたびに木槌が一番下の段を
  右へ打ち抜く。最初のタップで `rang`。揺れている間のタップは 1 回だけ覚えておき、止まったら打つ。
- **おみくじは頭か胴のどれか 1 つに潜ませる**(作る時に乱数で決める。見せ方だけで抽選の結果は変えない)。
  その段を打つと紙のおみくじが飛び出し、浮き上がって回り、開くとレア度が出る(結果が届くまでは
  折ったまま回って待つ)。積みが崩れた時は、潜んでいた段から出す。
- 当たりは円柱ではなく四角(半径 × 0.88)。四角をぴったり積むと、横へ滑らせた時に角の当たりが
  横向きに出て、打った段がその場で止まった。**打った段は積み・台と当たらないようにして抜けさせる**
  (地面と、先に抜けた段とは当たる)。上の段は少しだけ右へ引きずる。
- 落ちた積みが着いた時に、既定の硬さだとめり込みの押し戻しで頭が跳ね、積みが横へずれていった。
  当たりを少し柔らかく(硬さ 5e6・緩和 8)、反発 0、段どうしの摩擦 0.6 にし、積みに残っている段は
  上へ 0.1m/s より速く動かさない。これで 5 段打ってもずれは 5cm 未満(検証は 6cm 未満を確かめる)。
  打つまでは積みを眠らせる。
- 打つ瞬間はカメラが左手前に寄り(木槌と段が並んで見える)、0.3 倍のスロー。縦長の画面は横幅が
  狭いので、もっと左から木槌の振りかぶりまで入る向きで見る(横長と同じ向きだと木槌が画面の外だった)。
  動きを減らす設定では寄らずスローもしない。結果はおみくじの正面。おみくじは打った瞬間の段の
  位置から出す(紙が出る頃には段は画面の外まで飛んでいる)。
- 打つのは 1 本目の指・左クリックだけ(右クリックや 2 本目の指では打たない)。
- 打ち始めてから 8 秒打たなければ、自動で打ち続ける(止まったままにしない。またタップしたら止める)。
  「うまくできないとき」のボタンは最後まで自動で打つ。潜ませる段の指定がおかしい・全部打ち抜いても
  出なかった時は、最後の段から出す。結果が 25 秒届かなければ閉じる(ページが取り直す)。どんな場合も 45 秒で閉じる。
  WebGL が使えない時は、おみくじが開くだけで見せる。
- ヘッドレス検証は `web/scripts/simulate-omikuji-daruma.js`。シード × 打ち方 3 通り(止まったらすぐ・
  連打・のんびり)× 潜ませる段 6 通りで、打つたびに一段ずつ抜けて潜ませた段から出ること、
  崩れないこと、積みがずれないこと、押して崩した時も出ること、20fps でも出ることを確かめる。

#### 隠しあみだくじ(amida)の設計

- 途中の横線は、**選んだ後、結果が届いてから組み立てる**(`omikujiAmida.js` の `buildLadder`)。
  選ぶ前に見えているのは縦線と下の端(レア度。毎回シャッフル)だけで、途中は霞に隠れて
  いるので、後から組み立てても嘘にならない。
- 組み立ては、ふつうのあみだの規則(同じ段で隣り合う横線は置かない)でランダムに組み、
  選んだ線が結果の端に着くものが出るまで引き直す(1回あたり約 1/7)。200 回で決まらなければ、
  最後の数段で狙いの端まで横へ運ぶ横線を足して必ず着かせる。
- 光は折れ線に沿って一定の速さで下り、霞は光の少し先まで晴れる(横線は霞の下に描く)。
- 検証は `web/scripts/test-omikuji-amida.js`。全ての選択×全ての端×シード 60 で、必ず狙いの
  端に着くこと、規則違反の横線が無いこと、引き直しを使い切った場合の後始末も確認する。

#### おみくじ筒(tube)の設計

- 筒をつまんで上下に振る。上下の向きが 22(論理座標。画面の px ではない)以上動いてから切り返した回数が 4 回で完了。
  「うまく振れないとき」のリンクで自動で振る。
- 完了したら筒をひっくり返し、口から番号の棒が出る。**番号(どの引き出しか)は結果が届いて
  から決める**。引き出しは閉じていて中は見えないので、後から決めても嘘にならない。
- 結果がひっくり返す途中に届いても、ひっくり返し終えてから棒を出す(途中で棒の
  アニメーションを始めると、ひっくり返す動きが止まって筒が傾いたままになった)。
- 振っている途中で儀式が済むので、その後の指離し(touchend / click)がスキップに
  食われないよう、離した時点から 0.6 秒はスキップを受け付けない。振り続けて 1.5 秒後に
  離すと、札が出る前に演出が終わってしまった。
- 位置と回転は外側の `<g>` の transform 属性、カラカラの揺れは内側の `<g>` の CSS
  アニメーションに分ける。同じ要素に付けると CSS の transform が属性を上書きして、揺れる
  たびに筒が定位置へ飛ぶ。
- 札の文字は1文字ずつ縦に積む。絶対配置の札に `writing-mode: vertical-rl` を使うと、札の
  高さが文字に合わず、文字が札の外にはみ出した。

#### 和風ピタゴラ(pitagora)の設計

- **物理エンジンを使わない。** 玉の位置も仕掛けの動き(絵馬の倒れ方、跳ね板、鹿威しの傾き)も
  時間の関数で振り付ける(`omikujiPitagora.js`)。毎回同じ動きになり、詰まらない。
- 前半は横長の 2D の装置(幅 1900)で、カメラが玉を追って横に動く。谷越えはスロー
  モーション: 跳ね板で速く飛び出し、谷の真ん中で急に 1/7 ほどの速さに落として、着地の
  手前でまた速くする(全体を少しずつ遅くするだけでは、比べる速い場面が無くスローに見え
  なかった)。スローの間はカメラが玉にアップになり、上下の黒帯・周りの暗がり・玉の残像を出す(文字は
  出さない)。
- 鹿威しは、樋の口を竹筒の上面の口の真上に置き、水が流れて筒に注がれる(筒の傾きに
  合わせて水の落ちる先が上下する)。
- 鳥居の中は、真ん中の柱に巻き付く1本の螺旋のレール(`helixPoint` / `helixRailPaths`)。
  レールは柱の奥と手前に分けて、奥のレール → 奥にいる玉 → 柱 → 手前のレールの順に重ね、
  玉が柱の裏へ回るのが見えるようにする(輪を何段か並べただけの絵では、玉が輪に乗らず
  螺旋に見えなかった)。
- 音の書き文字(「カコーン」「ドン」)は出さない。鹿威しが石を打つ所は石から広がる輪と
  破片と画面の小さな揺れ、太鼓は広がる衝撃の輪で見せる。
- 回転盤で最低1周し、結果が届いていれば、玉が手前の真ん中に来た所で出口のレールへ
  まっすぐ右に出て、カメラが玉に寄る。3D はこの寄りの画面と同じ構図(真横から見た、
  右へ転がる玉とレール)で始めて重ね、玉を中心に後ろへ回り込む。玉の大きさ・位置・速さ・
  地平線の高さを 2D の寄りの画面にそろえてあるので、場面が切れずにつながる
  (`EXIT_ZOOM` / `EXIT_SIDE_DIST` / `EXIT_PITCH`)。回り込む間はあみだの横線に
  着かないよう、最初の直線(`POV.lead`)を長めにしている。結果が
  遅れたら、届くまで回転盤で回って待つ(25 秒で着地させるのは他の種類と同じ)。
- 3D のあみだは、3D に切り替わる時点(結果が届いた後)で、入る線が結果の門に着くように組み立てる
  (`buildRoute`。中身は隠しあみだと同じ `buildLadder`)。隠しあみだより段を多く、横線を
  密にしている(15 段・確率 0.45。横線は平均 29 本ほど、曲がる回数は平均 8.5 回)。視点に入った時点で全体が見えて
  いるので、途中で形が変わることはない。門の並び(レア度)は毎回シャッフルし、入る線は
  ランダム。カメラは常に進行方向を向き、曲がるたびに回るので追いにくい(読もうと思えば読める)。
- 3D は自前の透視投影(`project` / `projectSegment`)で canvas に線を描く。レールは線だけ
  なので、3D のライブラリは使わない。
- 描画の重さ: 門の札は最初に1回だけ画像にして、毎フレームは拡大縮小して貼る(毎フレーム
  違う大きさで文字を描き直すと、文字の描画がキャッシュに乗らず重さの大半を占めた)。線は
  色と太さごとにまとめて描く。まとめ描きは描く順番が崩れるので、枕木をすべて描いてから
  レールを描く。CPU を3倍遅くした条件で、描画は 1 フレーム 50ms → 1ms 程度になった。
- 検証は `web/scripts/test-omikuji-pitagora.js`。全ての入る線×全ての門×シード 40 で必ず
  狙いの門に着くこと、道のりが縦と横だけで前に進むこと、2D の区間の境目で玉が飛ばないこと、
  投影がカメラの後ろを描かないことを確かめる。

#### 指でつまんで動かす装置の注意(MouseConstraint の衝撃)

儀式中に物体の位置を `Body.setPosition` で置き直す装置(賽銭。2D だった頃のだるまも)は、
**`constraintImpulse` も 0 に戻す**。ドラッグ中は MouseConstraint がウォームスタート用の
衝撃を物体に溜めていて、位置と速度を上書きしても消えない。放した次の更新で溜まった衝撃が
位置に足され、指の方向へ蹴り出される。だるまでは 50° を越えて引いて放すと木槌が一回転して
積みの上に乗り、止まった。賽銭では下へ引っ張って放すと、上の数段の釘をすり抜けて飛んだ。

位置を直接置く各装置の検証スクリプトではこの経路を通らないので、
`web/scripts/simulate-omikuji-drag.js` で、偽のマウスを本物の MouseConstraint に渡し、
OmikujiScene と同じ順序でつまむ→動かす→放すを掃引する(賽銭 135 点。だるまは 3D になりタップで打つだけになったので外した)。

### デプロイ

- `omikujiGo` は HTTP 関数として dev/prod 両ワークフローでデプロイ(`sanpaiGo` と同型。
  GitHub認証情報は不要)。POST のため Hosting rewrite は付けず、フロントは関数を直叩きする。

## GitHubイベントの取得件数(#239)

参拝時の取得は `/users/{name}/events/public` で、**公開イベントのみ**。
以前は1ページ(100件)だけ取って終わりだったため、前回の参拝から公開イベントが
100件を超えると**超過分を永久に取りこぼしていた**。90日を過ぎたイベントは
GitHub からも返らなくなるので、後から拾い直せない。活発に動いた人ほど損をする。

`Link` は使わず、`page=` を上限まで辿る。

- **上限は3ページ(300件)**。Events API はそれ以上返さない(`githubFeedMaxPages`)
- **取得済みの範囲に入ったページで打ち切る**(`reachedSince`)。イベントは新しい順に
  返るので、`since`(前回の参拝時刻)以前のものが1件でも混ざればそれ以上遡る必要はない。
  **普段の参拝は1リクエストのまま**で、全ページ舐めるのは初回参拝や、久しぶりの
  参拝で100件を超えている人だけ
- 埋まっていないページが来たらそこで終わり(存在しないページを叩かない)
- **イベントIDで重複を除く**。ページの取得中に新しいイベントが増えると窓がずれ、
  同じイベントが2つのページに載ることがある。重複したまま進めると、同一バッチ内で
  同じドキュメントへ2回書くことになり Firestore に弾かれて**参拝そのものが失敗する**
  うえ、ポイントと能力値も二重計上になる。1ページだけ取っていた頃は GitHub が
  ページ内のID一意を保証していたので起きなかった
- **途中のページで失敗したら参拝ごと失敗させる**。取れた分だけで進めると
  `last_sanpai` が進んでしまい、取れなかったイベントを二度と拾えない
  (取りこぼしを止めるための変更なので本末転倒)。失敗しても `last_sanpai` は
  書き換えないのでやり直せる

注意点:

- **過去の取りこぼしは復元できない**。今後の取りこぼしが止まるだけ
- 二重計上は起きない。`github_activities` はイベントIDをドキュメントIDにしており、
  集計対象も `created_at > last_sanpai` で絞っている
- ポイントは `len(splited)/5` のままなので、1回の参拝での上限が +20 から +60 になる
  (取りこぼしを止めるのが目的で、分母は据え置き)
- 書き込みは `firestoreBatchMaxWrites`(500)ごとに分割する。100件しか取っていなかった
  頃は上限に当たりようがなかったが、300件まで遡るようになって余裕が減ったため

## 参拝履歴(草グラフ)エンドポイント sanpaiHistoryGo

ユーザーページをポートフォリオとして使えるようにする取り組みの第一弾。
参拝履歴を GitHub のコントリビューショングラフ風のヒートマップ(草)で表示する。

### データ源と集計

- 参拝成功時に書かれる `users/{github_id}/sanpai_logs`(`add_point`, `timestamp`)を
  読み取り専用で集計する(**新規の書き込みは追加していない**。過去分の履歴が
  そのまま草になる)。expire/noaction の参拝はログが無いため草にならない
  (=実りのある参拝だけが生える)。
- 日付は **JST固定** で切る(`app/functions-go/sanpai_history.go` の
  `aggregateSanpaiDays`。純関数でユニットテスト済み)。
- レスポンスは日別集計(`{date, count, points}` の昇順配列)のみで、
  全期間でも高々1800日分程度と小さい。

### API

- `GET sanpaiHistoryGo?user={screen_name}` … 直近371日(53週)。
  `timestamp >= 開始日` の範囲クエリのみで読む量を抑える。
- `GET sanpaiHistoryGo?user={screen_name}&all=1` … 全期間(最古のログから)。
  履歴全量の読み取りが走るため、フロントは**明示的な「全期間を解析する」
  ボタンでのみ**呼ぶ(2021/12/31リリースから約5年分の履歴がある)。

### キャッシュ(ranking と同じ方針)

- 公開データで URL が `user`/`all` でキー分離されるため CDN の共有キャッシュに載せる。
  `app/firebase.json` に `/sanpaiHistoryGo` の Hosting rewrite を追加し、フロントは
  `rankingBaseUrl || apiUrl` 経由で取得(ranking.vue と同型)。
- デフォルト: `public, max-age=60, s-maxage=300, stale-while-revalidate=600`
  (参拝直後に草が生えるのが見えるよう短め)。
- 全期間: `public, max-age=300, s-maxage=3600, stale-while-revalidate=86400`
  (過去分はほぼ不変・重い読み取りの再実行を抑える)。

### フロント

- `web/components/sanpaiGrass.js` … 週折り返し・月ラベル・年分割の純関数
  (Node で決定論的に検証。omikujiFox.js と同じ流儀)。
- `web/components/GrassGrid.vue` … 1期間分のグリッド描画(直近1年と年別表示で共用。
  チャートライブラリ不使用のCSSグリッド)。
- `web/components/SanpaiGrass.vue` … 取得と状態管理。直近1年+「全期間を解析する」
  ボタンで年ごとの草を縦に並べる。設置場所は `/u/{userName}`(公開)と `/dashboard`。

## Hugging Face の実績 hfStatsGo

マイページと公開プロフィールに「Hugging Face の実績」を出す(`web/components/HfStats.vue`)。
**ランキング(せんとうりょく)には入れない**(使っている人が少なく、入れると不公平になるため)。

- `GET ?user={screen_name}` → `{linked, hf_user, stats, fetched_at}`。ひも付けていなければ `linked: false`
  (公開プロフィールではカードごと出さない)。`stats` はモデル・データセット・Space の数、いいねと
  ダウンロード(累計)の合計、フォロワー、最近更新した 5 件。HF の公開 API(認証なし)を読み、
  `users/{id}.hf_stats` に 6 時間キャッシュする。HF 側の失敗時は古いキャッシュを返す。
  合計は一覧の最大 100 件(最近更新した順)から出すので、それ以上持つ人は少なめに出る。
- `POST {github_id, hf_user}`(Bearer 必須。pinnedReposGo と同じく ID トークンの UID と
  `auth_user_uid` の一致を確かめる)→ ひも付け。`hf_user` が空なら外す。
- **本人確認**: HF のプロフィール設定の「GitHub username」は `GET /api/users/{hf_user}/socials` の
  `socialHandles.github` で公開されている(公式ドキュメントには無く、試して見つけた入口)。
  そこの GitHub 名とログイン中の GitHub アカウント(screen_name)が一致したら認める(大文字・小文字・
  `@`・URL 形式は区別しない)。HF のプロフィールを書き換えられるのは HF の本人だけ、こちらの GitHub
  ログインは GitHub で本人確認済みなので、両方が一致すればなりすましはできない。キャッシュを取り直す
  たびに確かめ直し、合わなくなったら実績を消して表示を止める(`hf_mismatch` に記録し、6 時間は HF に問い合わせない。マイページに理由を出す。ひも付け直せば戻る)。CDN は 2 分(外した・止めた後、公開ページから 2 分ほどで消える)。

## プロフィール統計(ストリーク・称号)エンドポイント profileStatsGo

ポートフォリオ第二弾。`GET profileStatsGo?user={screen_name}` が
sanpai_logs / omikuji_logs を集計して返す(表示: `web/components/ProfileStats.vue`、
設置は `/u/{userName}` と `/dashboard`)。

- **参拝統計**: 累計回数・累計ポイント・初参拝日・連続参拝ストリーク(現在/最長)。
  ストリークは草と同じ日別集計(JST)から `computeStreaks`(純関数)で算出。
  「今日まだ参拝していない」場合は昨日までの連続を継続中として数える。
- **おみくじ統計**: 抽選成功時に `users/{id}/omikuji_logs`(`entry_id`, `tier`,
  `timestamp`)を書くようにした(#156〜)。導入以前の抽選は遡れない。
- **年間の記録と年間の実績**: `years` に年ごとの集計と実績を返す
  (後述「年間ランキングと年間の実績」)。
- **称号(バッジ)**: 参拝回数・ストリーク・レベル・おみくじ結果から導出する17種
  (`badgeDefs`)。達成/未達成の全件を返し、フロントで未達成をグレー表示する。
  レベルは status キャッシュ(`status.level`)から読む。
- キャッシュ: 草のデフォルトと同じ
  `public, max-age=60, s-maxage=300, stale-while-revalidate=600`
  (`/profileStatsGo` の Hosting rewrite 経由)。

## GitHub実績統計エンドポイント githubStatsGo

ポートフォリオ第三弾。`GET githubStatsGo?user={screen_name}` がGitHub公開APIから
公開リポジトリ・スター・フォロワー等を取得・集計して返す
(表示: `web/components/GithubStats.vue`)。

- 取得: `GET /users/{login}`(followers/public_repos/created_at)+
  `GET /users/{login}/repos?per_page=100&type=owner`(最大3ページ=300件)。
  認証は sanpaiGo と同じOAuth App資格情報のBasic認証(5000req/h)。
- 集計(`aggregateGithubRepos`、純関数): スター/フォーク合計・言語割合
  (主要言語のリポジトリ数)・スター上位4件の代表リポジトリ。
  **フォークはリポジトリ数内訳のみに数え、スター・言語・代表からは除外**
  (本人の実績ではないため)。
- キャッシュ2段構え:
  - Firestore: ユーザードキュメントの `github_stats` + `github_stats_fetched_at` に
    **6時間**キャッシュ。GitHub障害時は期限切れでもstaleを返す(可用性優先)。
  - CDN: `public, max-age=300, s-maxage=3600, stale-while-revalidate=86400`
    (`/githubStatsGo` の Hosting rewrite 経由)。

## READMEバッジエンドポイント badgeGo

ポートフォリオ第四弾。`GET badgeGo?user={screen_name}` が shields.io 風の
フラットバッジ(SVG)を返す。GitHubのプロフィールREADMEに

```
[![でばっぐ神社](https://d-shrine.jp/badgeGo?user=X)](https://d-shrine.jp/u/X)
```

と貼ると「⛩(鳥居アイコン) でばっぐ神社 | Lv.42 戦闘力 9999」が表示される
(マイページにコピー用スニペットUIあり)。

- 値は status キャッシュ(`status.level`/`status.total`)から読むだけで、
  重い集計はしない。キャッシュ未計算は「参拝求ム」。
- **未登録ユーザーにも200で「未登録」バッジを返す**(README内の画像は
  非200だと壊れた画像アイコンになるため)。
- テキスト幅は ASCII≈7px・全角≈12px の近似で算出(shields実測値の代替)。
  鳥居アイコンは絵文字でなくSVGパスで描く(閲覧環境のフォント差の影響を受けない)。
- キャッシュ: `public, max-age=3600, s-maxage=3600, stale-while-revalidate=86400`
  (未登録バッジのみ5分)。`/badgeGo` の Hosting rewrite 経由。

## レーダーチャート(でばっぐのうりょく)の割合表示

能力値は参拝で単調増加するため、絶対値の固定スケール(0-150)ではベテランが
全軸振り切った五角形になりバランスの形が見えなかった。そこで表示を
**「最も高い能力に対する割合(%)」** に正規化した(#159で合計比を導入、
#160で最大能力比に変更)。

- 割合 = round(能力値 / 最大能力値 × 100)。全て0(未参拝)は全軸0。
- 最強能力が100%=外周になり、**全能力が同値なら満点の五角形**になる。
  苦手分野だけが凹むので直感的(合計比だとバランス型が各軸20%の
  小さな五角形にしかならないため不採用)。スケールは0〜100%・グリッド20%刻み。
- 正規化は**描画側のみ**で行い、APIレスポンス・`status` キャッシュの `chart` は
  絶対値のまま(status_version のバンプ不要・後方互換)。
  - Web: `web/pages/dashboard/index.vue` / `web/pages/u/_userName.vue` で正規化、
    `web/components/charts/powerChart.vue` の max=100
  - OGPカード: `internal/ogpimage` の `chartPercentages`(純関数)+ `radarMaxPercent`
- OGP画像はGCSにキャッシュされるため、オブジェクト名を世代付き
  (`ogps/{user}_v3.webp`、`userogp.go` の `ogpObjectName`)にして旧カードを無効化。
  描画内容を変えるときはこの世代を上げること(旧世代は scheduled_ogp_delete が掃除)。

## ミニゲーム(`/games`)

おみくじとは関係のない、単独のミニゲーム。一覧は `web/pages/games/index.vue`、各ゲームは
`web/pages/games/<id>.vue`(ゲームを増やしたら一覧の `games` に足す)。

### 韋駝天(いだてん。`/games/ostrich`)

名前は足の速い神様「韋駄天」の「駄」を駝鳥の「駝」にしたもの。

ログインしなくても遊べ、サーバーとは通信しない。

- ベースは Chrome の通信できない時の恐竜ゲーム。ダチョウが走り続け、地面でタップ(スペース
  キー / ↑)するとジャンプ、空中でタップすると羽ばたく(Flappy Bird)。
- 障害物:
  - サボテン(跳ぶ)、カラス(低い = 跳ぶ / 高い = 走り抜ける)
  - 鳥居: 上のすき間(大きな勾玉。点は3倍)を羽ばたいてくぐるか、下のすき間を走り抜ける
  - 堀: 地面が長く途切れる。ジャンプの滞空より長いので、羽ばたき続けないと越えられない
- 勾玉: ときどき浮かんでいて、取ると点。白 5 / 青 10 / 緑 20 / 赤 50 / 紫 100。黄色(10 点)は
  7 秒間の無敵で、当たった障害物を壊し(+15)、カラスは当たる前に逃げる。堀には無敵でも落ちる。
- 難しさは走った時間で上がり続ける(150 秒で level が最大)。速さが上がり、重力が強くなって
  ジャンプが短く鋭くなり、障害物の間隔が最大 40% 詰まり、サボテンが高くなり、鳥居の上の
  すき間が狭くなる。当たり判定は難しさで変えない(同じ当たり方で結果が変わるのはおかしい)。速くなるだけだと 1 回のジャンプで進む距離が
  伸びて単発の障害はかえって楽になる(検証で確かめた)ので、重力と間隔も変える。
- もう1回遊びたくなる工夫: タップですぐ再開、コース上にベストの位置の旗、走っている最中の
  「ベスト更新！」、スコアの称号(ひよこ〜ダチョウ神)と「次の称号まであと◯」。
- ハイスコアは DB に記録せず、端末の localStorage(`debug-shrine:ostrich:best`)にだけ保存する。
  終わると、スコア・称号・ベスト・勾玉の数・日付・サイト名の札をゲーム画面の下に出す。「画像を
  保存」はゲーム画面と札を1枚の PNG にまとめる(共有できる端末ではシェアシート)。
- タブを離れると一時停止し、タップで再開する。走っている間は「はじめる」ボタンを出さない。
- ルールは `web/components/ostrichGame.js`(純関数、固定刻み 1/120 秒、乱数を注入できる。
  描画に伝える出来事は `g.events` に積む)、描画と操作は `web/components/OstrichRun.vue`、
  ページは `web/pages/games/ostrich.vue`。トップページ(ログイン後)に「ミニゲームで遊ぶ」。
- 検証は `web/scripts/test-ostrich-game.js`:
  - 先読みの自動操縦(0.6 秒先まで「押す / 押さない」を試す)で 200 秒(難しさ最大の後まで)
    走り切れる = よけようのない配置が出ない。鳥居は上だけを通る版、反応を 60ms 遅らせた版でも
    確かめる。堀の上(水の上)に次の障害物が置かれない
  - 当たり判定は難しさで変わらない
  - 鳥居の下のすき間は、難しさ最大でも走ったまま抜けられる
  - 一番詰まった間隔の高いサボテン 2 つの、2 つ目を跳べるタイミングの幅が、序盤の約 330ms
    から 150 秒以降は約 170ms まで狭くなる(= 少しのミスで終わる)
  - 堀は跳ぶだけでは落ちる。黄色の勾玉で無敵になり、障害物を壊して進める。無敵でも堀には落ちる
- 将来はポイントを消費して遊べるようにする予定(今は無料・回数無制限のお試し)。

### 神楽ビート(リズムゲーム、`/games/rhythm`)

和のテイストの曲(4 曲から選ぶ)に合わせて、鈴・太鼓・柏手の 3 レーンを叩く。ログイン不要、サーバーとは
通信しない。ハイスコアは曲ごと・難易度ごとに端末の localStorage(`debug-shrine:rhythm:best-by-song`、
`{ 曲の id: { 難易度: 点数 } }`)にだけ保存する。1 曲だけだった頃の記録(`debug-shrine:rhythm:best`)は
「御神楽」に引き継ぐ。最後に選んだ曲も覚えておく(`debug-shrine:rhythm:song`)。

- 譜面は `web/components/rhythmChart.js` が曲の音の並びから作る(曲で実際に鳴っている音の時刻に
  置くので、叩くと曲と合う)。鈴 = メロディ(ボーカル・尺八・篠笛・篳篥)・掛け声、メロディの無い
  所は三味線・ギターのリフ・琴、太鼓 = キック・和太鼓、柏手 = スネア・クラップ・締太鼓。
  下の個数は「御神楽」のもの(曲の速さで変わる)。
  - 参拝(やさしい): 2 拍ごとの頭くらい(平均 2.5 個/秒)。同じレーンは 4 ステップ以上あける
  - 祈願(ふつう): 拍の頭のメロディ、小節の頭・真ん中の太鼓、2・4 拍目の柏手(平均 4.4 個/秒)。
    特に長いボーカルだけ長押し。同じレーンは 3 ステップ以上あける
  - 修行(むずかしい): ボーカルのメロディをなぞる(平均 6.8 個/秒)。長いボーカルは長押し
  - どちらも同時押しは 2 本まで。長押しの間、そのレーンに次の音符は置かない
- 判定は ±45ms = 極、±90ms = 良、±135ms = 可、それより外 / 叩かずに過ぎた = 不可。長押しは終わりの
  0.12 秒前まで押し続けたら成功。点数は満点 1,000,000(極 1・良 0.7・可 0.3)、正確さで大吉〜凶。
- 時刻は音の出力に合わせる(`getOutputTimestamp` で、耳に届いている曲の時刻を出す。入力はイベントの
  `timeStamp` を同じ時計に直して判定する)。タブを離れると音ごと一時停止し、タップで再開。
- スマホでダブルタップしても拡大しない(ゲーム画面は touch-action: none とタッチの既定動作を止める。
  ページにいる間は html に touch-action: manipulation、古い iOS 向けに素早い 2 回目のタップも打ち消す)。
  ピンチでの拡大は残す。
- 見た目: 奥へすぼまる 3 本のレーン、1 小節ごとに奥から迫る鳥居(サビで光る)、キックに合わせて
  脈打つ背景、叩くと火花と判定の文字、10 コンボごとの極で桜吹雪、20 コンボから画面の縁が金色に。
- 結果の札(評価・点数・判定の数・最大コンボ・ベスト・日付・サイト名)。「画像を保存」で正方形の
  画像にできる。描画と操作は `web/components/RhythmGame.vue`。
- 検証: `web/scripts/test-rhythm-chart.js`(すべての曲で: 音符が曲の音の時刻にある、レーンの間隔と長押し、同時押し
  2 本まで、修行が参拝より多い、密度、判定と点数)。

#### 曲と音

- 曲の一覧は `web/components/rhythmSongs.js`(id はハイスコアの保存に使うので変えない)。どの曲も
  音の並びの純関数で、区間の並びと 1 小節ずつ音を置く関数で書く(道具は `rhythmSongKit.js`)。
  - 「疾風迅雷」(`rhythmSongShippu.js`): 190 BPM・E マイナーの疾走和ロック。尺八がメロディ、
    歪んだギターのリフ(E と F がぶつかる和の響き)、津軽三味線のソロ、全音上げのラスサビ(約 71 秒)
  - 「祭ノ宵」(`rhythmSongMatsuri.js`): 140 BPM・G メジャーの祭り EDM。メロディは陽音階
    (G A B D E)、篠笛・締太鼓・当たり鉦のお囃子に四つ打ち、「ア・ヨイ!」「ソーレ!」
    「ワッショイ!」の掛け声(約 81 秒)
  - 「天ノ調」(`rhythmSongTen.js`): 128 BPM・E マイナーの雅楽トランス。笙の音の束、篳篥の
    メロディ、琴の 16 分のアルペジオ、ブレイクから盛り上げてドロップ(約 85 秒)
- 「御神楽」は `web/components/rhythmSong.js`。172 BPM・D マイナーの、和のテイストの
  ボカロ系。イントロ(三味線 → 和太鼓)→ A メロ → B メロ → サビ ×2 → 和のブレイク → 半音上げの
  ラスサビ → 締め(約 78 秒)。サビは王道進行(B♭ C Am Dm)、三味線は都節(D E♭ G A B♭)。
- 音は `web/components/rhythmAudio.js` が Web Audio でその場で合成する(音声ファイルは使わない)。
  - 歌の代わりのボーカルチョップ: のこぎり波を母音のフォルマント(3 つの帯域フィルタ)に通す。
    音の頭で下からずり上げ(しゃくり)、長い音には遅れてビブラート
  - 三味線・琴は弦の物理モデル(Karplus-Strong)を先に計算して使い回す。三味線の「さわり」は
    出力にだけ足す(繰り返しの計算に入れるとエネルギーが増え続けて音が割れた)
  - 尺八・篠笛・篳篥は、正弦波やのこぎり波に息の音と音の頭のずり上げ(篳篥は大きく = 塩梅)を足す。
    笙はリードの倍音を持つ波形を束ねる。歪んだギターは、音をまとめて 1 つの歪み(tanh)に通す。
    掛け声は 3 声のフォルマントで、子音(s・sh・y・w など)は雑音やフォルマントの動きで作る
  - トランスの刻み(16 分の開け閉め)は、和音を 1 本鳴らして音量だけ開け閉めする(軽い)
  - 曲は 0.15 秒先まで予約しながら鳴らす。叩いた時の効果音は鈴・太鼓・柏手 × 極・良・可・不可。
    効果音は曲のコンプレッサを通さずに出す(通すと、曲が大きい所で押し下げられて聞こえにくかった)。
    出口に音割れ防止のリミッター
- スマホで重くならないよう、1 音あたりの発振器を抑えている(シンセは 3 本、ボーカルは 1 本)。
  書き出して測ると、どの曲も一番重いところで処理は実時間の約 1/4〜1/3、音割れなし。
- 検証は `web/scripts/test-rhythm-song.js`(曲の長さ、音域、歌の拍頭がコードと濁らないこと、
  三味線が都節の音だけ、ラスサビの半音上げ)と `web/scripts/test-rhythm-songs.js`(すべての曲の
  長さ・時刻順・楽器が鳴らせること、メロディの小節の頭がコードと濁らないこと、祭ノ宵が陽音階、
  疾風迅雷の全音上げ)。

### 誤字祓い(`/games/typo`)

上から落ちてくる言葉(プログラミングの誤字と、日本語のよくある間違い)の、間違っている文字を
タップすると、らぼみが祓串を振って正しい文字に直す。ログイン不要、サーバーとは通信しない。
ハイスコアは端末の localStorage(`debug-shrine:typo:best`)にだけ保存する。

- ルールは `web/components/typoGame.js`(純関数)。言葉は `"ret{ru|ur}n"`({間違い|正しい})で書く。
  - 間違いの文字をタップ = 直る(左右 6px の余裕)。正しい文字をタップ = お手つき(コンボが切れる)
  - しめ縄まで落ちると紙垂(命)が 1 枚減り、3 枚で終わり
  - 点 = (100 + 直す所の数 × 50 + 高い所で直した分)× コンボの倍率。直すたびにお祓いゲージ
    がたまり、満タンでらぼみをタップすると「一斉お祓い」(画面の誤字をまとめて直す。点は半分)
  - だんだん速く・多くなり、25 秒から中くらい、60 秒から難しい言葉(l と 1、O と 0、壁と璧、
    2 か所ある言葉)が出る
  - 文字の幅は半角 = 0.6 マス、全角 = 1 マス。描く側も同じマスに 1 文字ずつ描くので、当たりと
    見た目がずれない
- らぼみを動かすのは `web/components/labomiRig.js`。1 枚絵に網目をかけて WebGL でゆがめる
  (呼吸・髪先と袴のすその揺れ・指の上下・祓串を手元を支点に振る)。瞬きは `web/components/labomiEyes.js`: 元の絵は変えずに、上に SVG(元の目を隠す肌色の被いと、
  まぶたの線)を重ねる。閉じ具合 c(0 = 開き 〜 1 = 閉じ)で被いと線を同じ値で動かし、c = 0 は元の絵
  そのまま。上まぶたが下りてきて、下まぶたは少しだけ上がって閉じた線で合わさる。閉じた線は元の
  ウインクの線を反転した形を、右目の位置(顔の傾きに合わせて少し大きく・上に・左回りに)に置く。
  被いは前髪・横の髪・頬の赤みにかからない形。元の絵の左目はウインクなので、瞬きは右目だけ。
  閉じる 80ms・閉じたまま 40ms・開く 120ms・次まで 3〜6 秒。ゲームでは閉じ具合 0〜1 の 6 段の SVG を
  画像パーツにして元の絵に重ねた絵を用意し、差し替える。目の形・位置・時間は RIGHT_EYE と TIMING に
  まとめてあり、描く処理と分けてある。WebGL が使えない時は絵をそのまま揺らす
- 言葉は約 290 個(プログラミング: 綴りの入れ替わり・コマンド・SQL・製品名・l/1 や O/0 など、
  日本語: カタカナ語・誤変換・四字熟語・工/エ や 口/ロ のような見分けにくい字。漢数字の「一」と長音の「ー」は
  初見では見分けられないので入れない)。別の書き方も
  認められている言葉(ウインドウ・スマートホン・すいません・少しづつなど)や、間違いの側も
  正しい言葉になるもの(使用です・進入禁止など)は入れない
- 演出と音は `web/components/TypoGame.vue`。タップすると、らぼみが祓串を振り、光が言葉へ走り、
  言葉の上に幻の祓串が現れて 左・右・左 と振る(振った跡に光の刃、紙垂がなびく。「さっ、さっ、さっ」
  の音)。振り終えた瞬間(IMPACT)に間違いの文字が砕け、放射状の光・衝撃の輪・「祓」の印・画面の
  白い光・揺れ・紙垂と光の粒が出て、金色の正しい文字に変わる。コンボ 10 かららぼみの周りに炎、
  20 から画面の縁が金色に燃える。一斉お祓いはカットイン(らぼみが祓串を 左右左右 と大きく振り、光の刃が残る)→ 光の柱 → 大きな「祓」の印と紙垂の嵐。
  らぼみのセリフは docs/character.md の口調
- 音は Web Audio でその場で作る(音声ファイルは使わない)
  - BGM(`web/components/typoMusic.js`): 和風チップチューン。152 BPM・D マイナー(E♭ を混ぜて都節の
    響き)、16 小節(約 25 秒)をくり返す。矩形波のメロディ・三角波のベース・ノイズのドラム・鈴と太鼓。
    難しさ(25 秒・60 秒)に合わせてアルペジオと 16 分のハイハット → 対旋律とスネアの連打を重ねる。
    一時停止で止まり、終わるとフェードアウト
  - 効果音(`web/components/typoSfx.js`): BGM に合わせたチップチューン風。タップ(シュッ×3 と
    砕ける瞬間のピュイーン)、直した(コインのような 2 音。コンボで高くなる)、お手つき、漏れ、
    一斉お祓い、光の柱、終わり
- 検証: `web/scripts/test-typo-game.js`(言葉の書き方と正しい形、タップの当たり・お手つき、
  漏れで終わる、一斉お祓い、難しさが上がる、上手な bot が 2 分遊べる)

### サイバー弾き盤(`/games/pinball`)

おみくじの演出「サイバー弾き盤」の盤面で遊ぶピンボール。ログイン不要。ハイスコアは端末の
localStorage(`debug-shrine:pinball:best`)、ログインしていればランキングにも送る。

- ルールは `web/components/omikujiPinball.js` の `newGame({ mode: "game" })`。おみくじと同じ盤面・物理で、
  違いは:
  - 結界が無い。真ん中の穴に落ちると玉を 1 つ失う(`lost`)。少し見せてから `nextBall` で次の玉を
    レーンに置き(`ready`)、3 つ失うと `over`
  - 点数 = 出来事の点(`GAME_POINTS`: バンパー 100・スリング 30・ドロップ 250・全部倒す 2,000・
    レーン 300・B/U/G 全部 3,000・スピナー 25・レーザー 100・磁力 500・ワープ 1,000・ランプ 1,500)
    × 倍率。倍率は B・U・G のレーンを全部点けるたびに +1(最大 ×5)、玉ごとに ×1 に戻る
  - 遊んだ時間(`playT`)は玉が盤面にある間だけ数える(送信の `duration_ms`)
- 画面は `OmikujiPinball.vue` に `arcade` を付けて使う(玉の視点の 3D・見取り図・フリッパーの操作は
  おみくじと同じ)。上に点数・残りの玉・倍率、出来事の文字に「+点」。ページは `web/pages/games/pinball.vue`
- 検証は `web/scripts/test-pinball-game.js`: 何もしないと玉 3 個で中央 16 秒ほどで終わる、近づいた玉の
  15% を打ち損ねる bot は中央 2 分半・3.4 万点ほど、点数は出来事の合計で 5 の倍数、サーバーの上限に収まる

### ランキングと実績(`minigameGo`)

ログインしている人だけ、遊び終わった結果をサーバーに送り、ランキングと実績(アチーブメント)に
記録する。ログインしていない人は今まで通り端末の中のベストだけ。決まりは
`app/functions-go/minigame.go`(純関数)、通信と保存は `minigame_api.go`。

- ゲームは端末だけで動くので、点数はいじろうと思えばいじれる(完全には防げない前提。ユーザー決定)。
  サーバーでは「ありえない値」だけ弾く(`mgCheck`):
  - 韋駝天: 遊んだ時間に対して点数が多すぎる(1 秒 200 点 + 300 まで)
  - 誤字祓い: 1 秒に直せる言葉の数(4 語 + 10)、1 語 600 点まで、コンボが直した数を超えない
  - 神楽ビート: 曲・難易度が既知、判定の数の合計が譜面どおり(`minigame_rhythm_totals.json`。譜面を変えたら
    `web/scripts/test-minigame-totals.js` が食い違いを教えるので JSON を直す)、判定の数から計算した点数
    (`rhythmChart.js` の `scoreOf`)と送られた点数が一致
  - サイバー弾き盤: 1 秒 20,000 点 + 20,000 まで(1 回の最大は 3,000 × 5)、点は 5 の倍数
  - 2 秒以内の続けての送信は `too_fast`
- 送信は本人だけ(ID トークンの UID と `users/{id}.auth_user_uid` の一致。`pinnedReposGo` と同じ)
- ランキング: 韋駝天・誤字祓い・サイバー弾き盤・神楽ビート(4 曲 × 3 難易度)の 15 個 × 歴代・週間・月間。
  週・月の区切りは期間ランキングと同じ日本時間(週は月曜始まり)。1 人 1 件で、その期間のベストだけ。
  - 保存先 `minigame_boards/{board}__{期間キー}/scores/{github_id}`(`score`・`updated_at`)。名前・アイコンは
    持たず、読む時に `users` から引く(変えた人は新しいもの、退会した人は載らない)。
    期間キーは `all` / `w2026-10-12`(週の月曜) / `m2026-10`。期間が変わると新しいキーに書くだけで、
    締めの処理は無い(古い期間の記録は残る)
  - board ごとにサブコレクションを分けているので、`score` の単一フィールドの並べ替えだけで済み、
    複合インデックスは要らない。順位は「自分より高い点の人の数 + 1」(集計クエリの count)。
    同点は同じ順位、並びは先に出した人が上(境目の同点のため 20 件多く読んでから並べ直して切る)
- 実績: 27 個(`mgAchievementDefs`)。条件は「値(`Metric`)が `Min` 以上」の形だけ。値はこの回の
  点数・コンボ・フルコンボと、`users/{id}/minigame/state` の累計(回数・直した語数・遊んだ曲・
  遊んだ日数)。`Live` の実績(この回の点数・コンボ)は、端末がゲーム中にその場で「実績解除!」を
  出し、記録は送信時にサーバーがする。一覧(`defs`)はサーバーから配るので、端末に条件の複製は無い
- マイページ・公開プロフィールの称号の欄に、`profileStatsGo` の `minigame`(全件と `achieved`)を出す

API(`minigameGo`):

| | |
|---|---|
| `GET ?board=typo&period=week[&me={github_id}][&limit=50]` | 上位(既定 50、最大 100)と `me`(順位・点) |
| `GET ?achievements=1[&me={github_id}]` | 実績の一覧 `defs` と、持っている実績 `achievements`・歴代ベスト `best` |
| `GET ?history=1&user={screen_name}` | 週ごとの記録(直近 12 週)。下の「週ごとの記録のグラフ」 |
| `POST {github_id, game, song?, level?, score, duration_ms(整数), max_combo, fixed?, counts?}` | 送信(Bearer 必須)。`ranks`(期間ごとの順位・ベスト・更新したか)と `unlocked`(新しく取った実績) |

board の id: `ostrich` / `typo` / `pinball` / `rhythm-{曲 id}-{easy|normal|hard}`。

フロント:

- `web/components/minigameOnline.js`(mixin): 3 つのゲームが使う。開いた時に実績の一覧と持っている実績を
  読み(ログイン時だけ)、遊んでいる間は `mgLive()` で `live` の実績を判定して通知、終わったら `mgSubmit()`
- `MinigameToasts.vue`: 「実績解除!」の通知(画面の上。押してもゲームの邪魔をしない)
- `MinigameRankLine.vue`: 結果の下の今回の順位(週間・月間・歴代)と「ランキング」ボタン。
  ログインしていなければ「ログインするとランキングに載ります」
- `web/pages/games/ranking.vue`(`/games/ranking?game=rhythm&song=ten&level=hard&period=week`):
  ゲーム・曲・難易度・期間のタブ、上位 50 と自分の順位
- `ProfileStats.vue`: 称号の下に「ミニゲーム」(取った実績だけ。分母は全種数)
- `MinigameHistory.vue`: マイページ・公開プロフィールの「ミニゲームの記録(週ごと)」。下の「週ごとの記録のグラフ」

#### 週ごとの記録のグラフ(`?history=1`、`minigame_history.go`)

1 回ごとの記録は持っていないので、週間ランキングに残っている各週のベスト
(`minigame_boards/{board}__w{月曜}/scores/{github_id}`)から作る。新しく保存するものは無く、
週間ランキングを始めた週からの分が出る。

- 直近 12 週(今週を含む)× 15 ボードを `GetAll` でまとめて読み、記録のある週だけ、順位(自分より
  高い人の数 + 1。`mgRankOf`)と人数を集計クエリで数える(並列 8)。終わった週の点は変わらないので、
  過去の週の順位はその週の締めの順位と同じ。退会した人も数に入る(ランキングの `me` と同じ)
- 返す形: `{boards: [{board, weeks: [{week, score, rank, entrants}](古い順)}], weeks: [12 週の月曜]}`。
  遊んでいないボードは入らない。知らない人は `boards: []`。CDN `s-maxage=300`
- フロントはボードを選ぶ欄と、週のベスト・週間順位の 2 本の折れ線(SVG)。ベストを更新した週の点を
  大きく、1〜3 位の点を金・銀・銅に。何も遊んでいなければ欄ごと出さない

## おみくじの物理乱数化(kuda)

おみくじの抽選乱数を Go の `math/rand`(疑似乱数)から 428lab/kuda
(https://kuda.kojiran.workers.dev)の**物理エントロピー**に置き換えた。
kuda は ANU の量子真空ゆらぎ+ガイガーカウンター(放射性崩壊)をプールし、
`GET /drop` で1バイトずつ払い出す(消費したバイトは不可逆削除)。

### kudaの原則に対するこちらの振る舞い

- **引いた値の拒否(rejection sampling)はしない**。値→確率の写像は
  スケーリングのみ(`bytesToUnitFloat` / `byteToUnitFloat`)。
- **疑似乱数へフォールバックしない**。枯渇(503)・停止・タイムアウト時は
  `{status:"no_entropy"}` を返し、フロントは「御籤の源が尽きておる」を表示。
  このとき `last_omikuji` は書かない=クールダウンを消費しないので、
  補充後すぐ引き直せる。
- peek(状態確認)はkudaに触れない。バイトを消費するのは実際の抽選だけ。

### バイト割当とエントロピー収支

- 1回の抽選 = **3バイト**: tier に2バイト(重み合計100に対する量子化誤差
  ~0.003%)、文言に1バイト(レア度ごと15件のflavor用途)。
- kudaのプールは1日1024バイト(ANU cron)+home注入 ≒ 約340回/日の抽選。
  クールダウン8hの現ユーザー規模では十分。
- `/drop` は並列3コール・全体タイムアウト4秒(`kuda.go`)。

### 出自の記録・表示

- 結果(`omikuji_result` 保存含む)に `entropy: {source:"physical",
  batches:[...]}`(kudaのバッチラベル。重複除去済み)を付与し、
  結果カード下部に「⚛️ この御籤は量子ゆらぎと放射性崩壊(物理乱数)が
  決めました」+バッチを表示する。導入前の結果には entropy が無く非表示。
- `omikuji_logs` にも `entropy_batches` を記録(監査用)。
- 接続先は env `KUDA_BASE_URL`(dev/prod とも本番kudaを使用。テストは
  httptest モックで実プールを消費しない)。

## 代表リポジトリのピン留め(pinnedReposGo)

公開プロフィールの代表リポジトリ(通常はスター上位4件の自動選出)を、
本人が指定した最大6件に置き換えられる(GitHub本家のピン留め相当)。

- **保存**: `POST pinnedReposGo {github_id, repos:["name",...]}`(Bearer必須)。
  空配列 = ピン解除(自動選出へ戻る)。
- **認可は既存より一段厳しい**: IDトークンのUIDとユーザードキュメントの
  `auth_user_uid`(registerGoがログイン毎に維持)の一致を必須にする。
  不一致・未設定は403(書き込み系設定のため。他人のピンは書き換えられない)。
- **メタデータはサーバー検証**: 保存する各リポジトリを
  `GET /repos/{screen_name}/{name}` で検証し(存在+owner一致)、取得した
  実値(stars等)を `users/{id}.pinned_repos` に保存する。クライアント申告値は
  使わない(スター数の自称詐称防止)。フォークは本人の明示選択なので可。
- **表示**: `githubStatsGo` が毎リクエスト `pinned_repos` を読み、あれば
  `top_repos` を置き換えて `top_repos_source:"pinned"` を返す(無ければ
  `"stars"`)。github_stats の6hキャッシュとは独立なので、ピン変更は
  CDN(s-maxage=3600)の失効後、最大1時間で公開ページに反映される。
- **フロント**: マイページの GithubStats に `editable` を付け、
  `RepoPicker.vue` で編集。候補一覧はブラウザから直接GitHub公開APIを取得
  (CORS可・低頻度なので未認証60req/hで十分)。

## ぽいんとランキング(points_ranking)

戦闘力(`status.total`)ランキングに加えて、ぽいんと(ユーザーの `exp`。参拝で
加算される累計ポイント)のランキングを並設した。

- **集計**: 既存の毎時スケジュール関数 `rankingUpdateGo` を拡張。
  `users` を `exp` 降順でもう1クエリ発行し(戦闘力とは別軸のため。片方の
  フィールドしか持たないユーザーも各軸で正しく拾える)、同点同順位・飛び番の
  競技ランキング方式で順位を付けて、同じ `cache_data/ranking_cache`
  ドキュメントの `points_ranking` 配列に保存する。新しい関数・トピック・
  スケジューラは増やしていない。
  orderBy の仕様により `exp` を持たないユーザー(参拝経験ゼロ)は除外される。
- **配信**: `rankingGo` のレスポンスに `points_ranking`(トップ100)と
  `my_point_rank`(`?screen_name` 指定時のみ、全件走査)を追加。1レスポンスで
  両ランキングを返すのでリクエスト数・CDNキャッシュキーは増えない。既存
  クライアントは新フィールドを無視するだけで互換。
  `points_ranking` は後付けフィールドのため、旧キャッシュドキュメントに
  存在しない間(新rankingUpdateGoの初回実行まで最大1時間)はエラーではなく
  空配列を返す(`ranking` 欠落がエラー扱いなのとは意図的に非対称)。
- **エントリ形状**: `{display_name, screen_name, image_path, point, rank}`。
  値のフィールド名は `battle_point` に対して `point`(ダッシュボードの
  「ぽいんと」表示と同じ値)。
- **フロント**: `Ranking.vue` に「⚔️ せんとうりょく / 🪙 ぽいんと」のピル型
  タブを追加。タブ切替は取得済みデータの表示切替のみで再フェッチしない。
  「あなたの順位」カード・一覧・単位(bp/pt)が連動する。

## kuda APIキー対応

kudaがAPIキー認証を導入(移行期間中は `REQUIRE_API_KEY=0` でキー無しも可、
フリップ後は401)。おみくじのkudaクライアントを先行対応した。

- **認証**: `KUDA_API_KEY` 環境変数(`kuda_...`)が設定されていれば
  `Authorization: Bearer` ヘッダで送る。サーバー間通信なのでヘッダレーンのみ
  使用(半公開キー `kudaq_` の `?key=` クエリレーンは使わない)。
  併せて `X-Client-Id: debug-shrine` を送り、kuda側の統計・監査で識別可能にする。
- **キーの注入**: GitHub Secrets `DEV_KUDA_API_KEY` / `PROD_KUDA_API_KEY` →
  デプロイworkflowの omikujiGo `--set-env-vars`。Secret未設定なら空=無認証の
  互換動作のまま。
- **エラー方針は不変**: 401(キー無効)・429(日次クォータ超過)も503(枯渇)と
  同じ「引けない」(no_entropy)。疑似乱数フォールバックはしない。
- **クォータ注意**: kudaの新規キー既定は30滴/日。おみくじは3バイト/回なので
  既定のままだと1日10回で頭打ちになる。キー発行時(ダッシュボード・Nostr認証)に
  daily_quota を用途に合わせて引き上げること。

## 週間・月間ランキング(#211)

トータルに加えて暦週・暦月(JST)のランキングを出す。指標ごとに作り方が違う。

- **期間の区切り**: 週は月曜0:00、月は1日0:00(いずれもJST)。`periodBounds`
  が現在時刻から週初・月初とキー("2026-07-20" / "2026-07")を返す純関数。
- **ぽいんと**: `users/{id}/sanpai_logs` をコレクショングループで横断し、
  `timestamp >= 週初と月初の早い方` で絞って `add_point` を合計する
  (週が月をまたぐ場合は週初が月初より前になるため、早い方を下限にして
  1クエリで両方を賄う)。ログは2021年から残っているので遡って正確。
- **せんとうりょく**: `users/{id}/battle_logs` を同じ形で横断して合計する
  (#226)。参拝1回で伸びた分をイベントとして積んであるので、ぽいんとと同じ
  やり方で期間の値が出せる。
  - 記録は参拝時(`sanpai.go`)。増分パスでは「新しい total − 基準にした
    キャッシュの total」、全件再計算パスでは `ComputePerformanceIncrement` に
    ゼロ基準と新着イベントだけを渡して**新着イベント自身の寄与**を測る
    (キャッシュとの差はキャッシュの誤りの訂正や、過去の全活動を初めて
    集計した分まで含んでしまうため)
  - 0以下は積まない。ログが無い期間は空になり、フロントはトータルへ
    フォールバックする

以前は `status.total` の期間開始時点スナップショット
(`cache_data/battle_baseline`)との差分で出していたが、`status.total` は
スコアであると同時にマイページ表示用のキャッシュでもあり、`statusGo` の
書き戻し(キャッシュが古いユーザーのプロフィールが開かれたとき)や
`statusCacheBackfillGo` によって参拝と無関係に書き直される。そのため
キャッシュの再計算がそのまま「期間中に伸びた分」として計上され、何年も
参拝していないユーザーが週間ランキングに現れていた。ログ方式はイベントを
合計するだけなのでこの問題が原理的に起きない(詳細は `battle_logs.go`)。

### 移行時の遡り作成 (`battleLogBackfillGo`)

`battle_logs` はログ方式への切り替え以降の参拝でしか積まれないため、切り替え
直前の期間は実際には伸びているのに記録が無く、ランキングから抜け落ちる。
せんとうりょくは `github_activities` の純関数なので、期間内の活動の寄与を
計算すれば伸び幅を復元できる。

- 対象は `期間開始 <= created_at <= last_activity_created_at` の活動。
  `last_activity_created_at` までの活動は既に `status.total` に取り込み済みで、
  今後の参拝でライブにログへ積まれることがないため、二重計上にならない
- 活動1件ごとに、その活動が起きた時刻で積む。能力値の加算は活動ごとの寄与と
  「直前の活動との間隔」による寄与の和なので、時刻順に1件ずつ直前の活動を
  渡して計算すれば合計は範囲全体をまとめて計算した場合と一致する。こうして
  おくと、どの期間で切っても正しく振り分けられる
- 積み終えたユーザーには完了印 `users/{id}/battle_log_backfills/{key}` を書き、
  次回以降はそれで飛ばすので冪等。**印はログを全部書いた後に置く**。
  `battle_logs` 側の `backfill_key` を印代わりにすると、書き込み途中で落ちた
  ユーザーが「完了済み」に見え、欠けたまま二度と埋まらない。印の無い書きかけの
  ログは、積み直す前に消してから作り直す
- 伸び幅ゼロのユーザーにも印を置く。置かないと再実行のたびに
  `github_activities` を読み直すことになり、先へ進めない
- `last_activity_created_at` が期間開始より前のユーザーは、`github_activities`
  を読む前に落とす。休眠ユーザーの全活動を読むだけで実行時間を使い切るため
- 書き込みは `BulkWriter` でまとめる。1件ずつ `Add` すると、活動数千件の
  ユーザー1人で数分かかる
- 1回の実行(タイムアウト540秒)で終わらない規模のため、6分で自分で切り上げる。
  強制終了されると書きかけのユーザーが出るので、その前に止める。続きは再キック
  で進む。`rankingCloseJulyGo` のように締めまで行う処理は、**見終える前に締めない**
  (欠けたアーカイブで確定してしまう)
- 定時実行は無い。Pub/Sub トピック `battle-log-backfill-go` へ手で publish する
  (`.github/workflows/kick-scheduled-function.yml`)

### 締めを取りこぼさない

締めは期間キーの変化で検出するため、**失敗したまま状態のキーを進めると、その
期間は二度と締められない**。そこで失敗した期間はキーを据え置き、次の実行で
自動的に再試行する(値はログの範囲集計なので、いつ締めても結果は同じ)。

既にキーが進んでしまった期間を後から締め直すために `rankingCloseRetryGo`
(Pub/Sub トピック `ranking-close-retry-go`、定時実行なし)を用意している。
直前の週と前の年(2026年以降)にアーカイブが無ければ締める。既にあれば何も
しないので冪等。

### 締め機能より前の期間を作る

締め機能を入れる前に過ぎてしまった 2026年7月は、`rankingCloseJulyGo`
(`ranking-close-july-go`、一度きり)で後から作る。復元の精度は指標で違う:

- **ぽいんと**: `sanpai_logs` が2021年から残っているので正確
- **せんとうりょく**: `github_activities` から復元するが、そこに入っているのは
  参拝時に取得できたイベントだけ。その月に参拝していないユーザーの活動は
  保存されていないことがあり、取りこぼしが出る

獲得ログの作成は 7/1〜7/27 に限る。7/27 以降は移行時のバックフィルで既に
作られているため、重ねると二重計上になる(`runBattleLogBackfillRange` の
`until`)。

本番は対象ユーザーが多く1回では終わらない。ログの復元が途中なら締めずに戻る
ので、`ranking-close-july-go` を「復元完了」のログが出るまで繰り返しキックする。

### 実行頻度

`rankingUpdateGo`(毎時)に相乗りする。usersの全件スキャンは既存のものを
再利用するので、表示情報(display_name/image_path)の追加読み取りは発生しない。

- せんとうりょくの期間ランキング: **毎時**。参拝直後に反映されないと体験が
  悪いため、コレクショングループ読み取りを毎時払う
- ぽいんとの期間ランキング: **3時間ごと**(`shouldAggregateSanpaiPoints`)。
  参拝ログの横断読み取りは期間中の参拝数に比例するため間引く。間引いた回は
  `MergeAll` によって前回値がそのまま残る。JST 0時は集計回に当たるので、
  週明け・月初の切り替わりは待たずに反映される。

期間集計が失敗しても(インデックス未作成・一時エラー等)ログを残して
トータルの更新は続行する。フロントは空の期間をトータル表示にフォールバック
するので、利用者側は壊れない。

### キャッシュドキュメントの持ち方

`cache_data/ranking_cache` に指標×期間ごとの2フィールドを持つ:

- `{battle,points}_{week,month}_top`: 上位100件(display_name/image_path つき)
- `{battle,points}_{week,month}_ranks`: 全ユーザー分の `{screen_name, value, rank}`

トータルのランキングは全ユーザー分を表示情報つきで持っており、ドキュメントの
1MiB上限に効く(N≒2,000〜3,500)。期間別で同じ持ち方をすると上限が一気に
縮むため、表示情報つきは上位のみにし、圏外の「あなたの順位」は軽量な
`*_ranks` から引く(順位カードは順位と値しか使わない)。

### Firestoreインデックス

`sanpai_logs.timestamp` をコレクショングループで使うため、
`app/firestore.indexes.json` の `fieldOverrides` に **COLLECTION_GROUP** スコープの
インデックスを追加した。fieldOverrides は自動の単一フィールドインデックスを
置き換えるので、既存の `sanpaiHistoryGo`(サブコレクション単位の
`where timestamp >= X`)が使う COLLECTION スコープの昇順・降順も併記している。
デプロイは既存の `firebase deploy --force` が firestore.indexes.json ごと出す。

### フロント

`Ranking.vue` に指標(せんとうりょく/ぽいんと)と期間(トータル/週間/月間)の
2段セグメントを置く。初期表示は**週間×せんとうりょく**。選択中の期間が空なら
**トータルにフォールバック**して注記を出し、記録が溜まれば自動で期間表示に戻る。
全期間を1レスポンスで受け取るのでタブ切替で再フェッチしない(CDNキャッシュ
キーも増えない)。トップページは幅が狭いので `:show-tabs="false"` でタブを
出さず、既定(週間、空ならトータル)だけを見せる。

## 進捗バーと NEXT exp

マイページの exp バーが、レベルが上がるほど常に満タンに見える不具合があった。
原因は2つで、どちらも `targetPoints` の意味の取り違え。

`GetLevel` は「戦闘力 <= 閾値」で判定するため、**Lv L の範囲は
(targetPoints[L-2], targetPoints[L-1]]**。つまり `targetPoints[L-1]` を1でも
超えれば Lv L+1 になる。

- **NEXT exp が1レベルぶん先だった**。`GetNextLevelExp` が `targetPoints[level]`
  (= Lv L+1 の**上限**)を返しており、そこに届く前にレベルが上がっていた。
  例: 5exp は Lv2 だが 6exp で Lv3 になるのに「NEXT 11 exp」と表示。
  正しくは `targetPoints[level-1] + 1`(到達したら実際に上がる値)。
  `TestGetNextLevelExp_ReachingItLevelsUp` が、NEXT に到達したらレベルが上がり、
  その1手前では上がらないことを全域で担保する。
- **バーが 累計 / 次レベル だった**。レベルが上がるほど分子と分母が近づくため、
  レベル帯の先頭にいてもほぼ満タンに見える(Lv54 の下限 50759 でも
  50759/55293 = 92%)。正しくは**今のレベルの中での進み具合**
  `(total - 下限) / (次レベル - 下限)`。下限は `GetLevelStartExp` が返し、
  API は `level_start_exp` として渡す。

報告例(Lv54 / 戦闘力 51217)では 85% → 10.1% になる。

### バーが「常に」満タンだった本当の理由(Vue 2 のリアクティビティ)

上の2つを直してもバーは満タンのままだった。マイページは `profile: {}` に
**1つずつ後からプロパティを代入**していたが、Vue 2 は空オブジェクトへの
プロパティ追加を検知できない。そして進捗バーは `v-if="!isLoading"` の外に
あるため**データ到着前に必ず一度描画され**、そのとき `next` が `undefined` で
`progressPercent` が 100 を返す。以降 `profile` は同じオブジェクトのまま
変更通知が飛ばないので、**この 100% がキャッシュされたまま二度と再計算されない**。

つまり計算式をどう直しても実行されていなかった。`profile` を丸ごと差し替える
(1回の代入にする)ことで初めてバーが動く。読み込み中は 0% を返すようにして、
データが来るまで満タンを見せないようにしている。

いずれも `total` の純関数なので、`fromFirestoreStatus` がキャッシュではなく
`total` から引き直す。status キャッシュの作り直しは不要。

Node版(`app/functions/performance.js`)にも同じずれがあるため併せて直したが、
Node版は Go へ全面移植済みで**一切デプロイされていない**(`index.js` は関数を
何も export しない)。Lv50超えの扱い(#215)のように Go だけに入っている修正が
既にあるため、**食い違ったときは Go を正とする**。Node版のテストはテーブル内
(Lv1-50)の範囲だけを検証する。

## レベル計算の上限(#215)

`GetLevel` は閾値テーブル `targetPoints` を先頭から見て「戦闘力 <= 閾値」の
最初のレベルを返すが、移植元(Node版 get_level)はどれにも当てはまらない場合
= 最高レベルの上限を超えた場合に **level=0** を返していた。テーブルは50件
(Lv50の上限39156)だったため、39156を超えた利用者が「Lv0」と表示された。
`GetNextLevelExp` も level=0 として `targetPoints[0]`=0 を返すので、マイページの
「NEXT 0 exp」と進捗バーの0除算も同時に起きていた。

対応:

- **テーブルをLv100まで延長**。Lv1-50 の閾値は1つも変えていない(既存ユーザーの
  レベルが下がらないよう `TestTargetPoints_Lv1To50Unchanged` で固定)。Lv51以降は
  実測した増分比(末尾で約1.084倍/Lv)をそのまま延ばした。Lv100の上限は約238万。
- **上限超えは最高レベル扱い**にして、二度と0に落ちないようにする。テーブルを
  延ばしてもいつかは超える人が出る前提の防波堤。
- **最高レベルでは NextExp に0を返さない**(進捗バーの0除算を避ける)。
  フロント側にも `progressPercent` で 0除算・100%超えのガードを入れた。
- **レベルはキャッシュではなく戦闘力から引き直す**。`status.level` は
  statusGo が書くキャッシュに残るが、`fromFirestoreStatus` と `readCachedLevel`
  (バッジ・称号が使用)は `status.total` から `GetLevel` で毎回求める。レベルは
  total の純関数なので等価で、閾値テーブルを直したときにキャッシュの作り直しを
  待たずに正しい値が出る(status_version を上げて全ユーザー再計算する必要がない)。
  ただし status キャッシュ自体が無い場合は 0 を返し、「未計算(参拝求ム)」の
  判定を壊さないようにしている。

## 過去ランキングのアーカイブと入賞称号(#220)

### 締め(アーカイブ)

週明け・月初(JST 0:00)に期間キーが変わったら、閉じた期間の最終結果を
`ranking_archive/{week|month}_{期間キー}` に保存して二度と変えない
(年の締めは後述「年間ランキングと年間の実績」)。
確定値は**締めの瞬間に計算し直す**(定期実行の最後の値を流用しない):

- **せんとうりょく**: 基準値を作り直す前に「旧基準値 → 現在値」の差分を取る。
  作り直した後では復元できないため、ロールオーバー処理の中で確定させる
  (`detectClosings` → `closePeriod` → `rollBattleBaseline` の順)
- **ぽいんと**: 閉じた期間の範囲 `[開始, 開始+1週/1ヶ月)` で `sanpai_logs` を
  集計し直す。終了を「現在の期間開始」ではなく「開始+1期間」にしているのは、
  関数が数期間止まっていても閉じる期間の範囲が伸びないようにするため

締めは**ぽいんとの3時間間引きに関係なく必ず走る**。締めに失敗しても基準値の
更新は続ける(止めると旧期間の差分が取れなくなり、二度と締められなくなる)。

保存内容は `battle_top` / `points_top`(上位10件・表示情報つき)と
`battle_ranks` / `points_ranks`(全ユーザー分の `{screen_name, value, rank}`)。
全員分の順位を持つのは、将来ユーザーページで順位の推移を出すため。
`partial` は集計を期間の途中から始めた期間(機能の導入直後など)の目印で、
基準値を作った時刻(`week_base_at` / `month_base_at`)が期間開始から90分以上
遅れていたら立てる。

### 配信

`rankingArchiveGo`:

- `type` は `week` / `month` / `year`
- `?type=week` → 期間の一覧(新しい順、既定26件・最大100件)
- `?type=week&period=2026-07-20` → その期間の確定結果

確定済みの内容は変わらないので、詳細は `s-maxage=86400` と長めに置く
(一覧は期間が増えるので1時間)。一覧は `period_type` の等価 + `period_key` の
降順なので複合インデックスを `firestore.indexes.json` に追加した。

### 入賞称号

締め時に各ランキング(週間・月間 × せんとうりょく・ぽいんと)の**1〜3位**へ、
順位ごとの称号を付ける(1位「〜王」、2位「〜2位」、3位「〜3位」の12種。`crownDefs`)。
順位はランキング表示と同じ数え方で、同点は同じ順位・次の順位は人数ぶん飛ぶ
(1位が2人なら2位は居ない。`placeIDs`)。値が0以下の人は入賞にしない
(伸び幅0しか居ない期間は誰にも付けない)。既存の称号と違い
**過去のイベントで事実から再判定できない**ため、`users/{id}.crowns` に
`{count, latest_period}` を貯める(`firestore.Increment` で加算。同じ期間のぶんは
二重に足さない)。
`profileStatsGo` が `crowns` として獲得回数と順位(`place`)つきで返し、
マイページでは通常の称号と分けて、1位は琥珀・2位は銀・3位は銅の色で見せる。

最初は1位だけだった。2位・3位を足した時に、すでに締めた期間の2位・3位にも
付けるため `crownBackfillGo`(Pub/Sub トピック `crown-backfill-go`、一度きり。
`.github/workflows/kick-scheduled-function.yml` で手でキック)を用意した。
全アーカイブの `battle_ranks` / `points_ranks` から2位・3位の回数を数え直して
**上書き**するので、重ねて動いても増えず、前後に締めが走っても合う
(数え直しにその期間のアーカイブも入る)。1位の称号には触らない。
**デプロイの直後に dev・prod それぞれ一度だけ**キックする。週明け・月初の JST 0:00
(締めの集計)とは重ねない。

アーカイブは screen_name で順位を持つので users の screen_name から引き当てる
(同じ screen_name が複数いる人は付けずにログに残す)。screen_name は再ログインで
GitHub の今の名前に変わるため、締めた後に名前を変えた人は変える前の期間のぶんが
付かない(前の名前を今は別の人が使っていれば、その人に付く)。また名前を変えた人が
締めで加算された後にもう一度動かすと、前の名前のぶんが数え直しで消える。
これが一度きりにしている理由。

### LV称号

レベル上限がLv100になった(#219)のに合わせて、序盤と終盤に称号を追加して
計8つにした: 氏子(Lv5) / 見習い神主(10) / 宮守(15) / 本殿の主(25) /
大神主(35) / 生き神(50) / 神域の主(75) / 露御読把和流の化身(100)。
既存3つの名前と条件は変えていない。

## 年間ランキングと年間の実績

### 年間ランキング(今の年)

暦年(JST。1月1日0:00 〜 翌年1月1日0:00)のランキング。ランキング画面の期間に
「年間」を足した。中身は週間・月間と同じく獲得ログ(`battle_logs` /
`sanpai_logs`)の合計。

1年ぶんのログを毎時読み直すと年末には読み取りが週間・月間の十数倍になるので、
**締め済みの月までの合計(基準)** を `cache_data/ranking_year_base` に持ち、毎時は
「基準 + 今月ぶん」で出す(`advanceYearBase` / `yearTotals`)。今月ぶんは月間
ランキングのために既に集計しているので、年間のための追加の読み取りは
**月が変わった最初の実行で、閉じた月を基準へ足す1回だけ**。

- 基準は `{year_key, through, totals}`。`through` は基準に入っている
  範囲の終わり(=今月の頭)。月が変わると `[through, 今月の頭)` を読んで足す。
  関数が数か月止まっていてもまとめて追いつく。年が変わったら空から作り直す。
  合計(github_id → 値)は JSON にまとめて1つのバイト列 `totals` で持つ。map のまま
  置くとキー1つごとに単一フィールドインデックスが張られ、人数が増えると
  1ドキュメントあたりのインデックス件数の上限(4万件)に当たるため
- 基準を作った後に、閉じた月の日付でログを書き足す処理(遡り作成の類)を流しても、
  途中経過の年間には入らない(年の確定値はログを集計し直すので入る)。入れたい
  ときは `cache_data/ranking_year_base` を消すと次の実行で作り直される
- 基準が進められなかった回(読み取りの失敗・時間切れ)は年間を書かない。
  基準が追いついていないまま今月ぶんを足すと、閉じた月が抜けた値になるため
- 結果は `cache_data/ranking_cache_year` に書く(全ユーザー分の順位リストが
  大きく、`ranking_cache` に足すと1MiB上限に近づくため別ドキュメント)。
  `{battle,points}_year_{top,ranks}` と、その値がどの年のものかの印
  `{battle,points}_year_key`
- `rankingGo` は本体と並べてこのドキュメントを読み、`periods.battle_year` /
  `periods.points_year` として返す。**印が今の年と違う指標は空にする**
  (年明け直後は新しい年の値が書かれるまで前の年の値が残る。ぽいんとは3時間ごとの
  間引きもある)。ドキュメントが無い・読めない場合も空にするだけで、週間・月間は
  巻き添えにしない。空の期間はフロントがトータルへフォールバックする
- 年間のぽいんとは週間・月間と同じく3時間ごと。せんとうりょくは毎時

### 年の締め

年が変わったら(`cache_data/ranking_period_state` の `year_key` の変化)、閉じた
年を `ranking_archive/year_{年}` に確定させる。確定値は基準を使わず、週間・月間と
同じく閉じた年の範囲でログを集計し直す。週間・月間との違い:

- **上位100件**を表示情報つきで残す(週間・月間は10件)。過去ランキング画面では
  10位まで出し、押すと残りを開く
- **全員ぶんの順位を本人にも残す**。`users/{id}.year_ranks.{年}` =
  `{battle_rank, battle_value, points_rank, points_value}`(圏外の指標は0)。
  アーカイブは screen_name で順位を持つので名前を変えると引けなくなるが、
  こちらは github_id にひも付く。アーカイブより先に書き、値の上書きなので
  やり直しても同じ結果になる
- 入賞称号は年間ぶんの6種(`year_{battle,points}_{first,second,third}`)
- 締めの書き込みは「年間順位 → 称号 → アーカイブ」の順(週間・月間も称号が先)。
  **アーカイブの存在が、締めが最後まで終わった印**になる。途中で落ちたらアーカイブが
  無いので次の実行で締め直され、称号は冪等なので増えない。称号を付けられなかった
  人が居た場合もアーカイブを書かずに戻る
- 閉じた期間の集計は範囲の上限もクエリに入れる(後から締め直すときに、年明け後の
  ログまで読まない)
- 1年ぶんのログを読むので、**読み取りだけ**を180秒で打ち切る
  (`closePeriodWithin`。`rankingUpdateGo` 全体は300秒で、ランキング本体の更新を
  巻き添えにしないため)。打ち切られたら何も書かずに戻り、年のキーを進めないので
  次の実行でやり直す。書き込みには時間の区切りを掛けない。
  また `rankingUpdateGo` はトータルのランキングを先に書いてから期間の処理に入るので、
  締めが長引いて関数の制限時間に掛かってもトータルの更新は済んでいる
- 毎回読み切れない規模になったら `rankingCloseRetryGo` を手でキックする
  (540秒。直前の週に加えて、前の年もアーカイブが無ければ締める)。
  `rankingUpdateGo` 側は、既にアーカイブがある年は締め済みとして扱い、年のキーを
  進める(同じ年を毎時読み直し続けない)

年間ランキングを入れたのは2026年の暮れ。年が明けてからデプロイされても2026年を
締められるよう、**年のキーがまだ無い最初の実行に限り、前の年のアーカイブが
無ければ締める**(`firstRunYearClosing`)。2025年以前は締めない
(`yearRankingFirstYear`)。

**2026年のせんとうりょくは7月以降の集計**になる(`battle_logs` があるのは
2026年7月から)。期間がログの始まりをまたぐとき、`rankingArchiveGo` は
`battle_since: "2026-07-01"`、`rankingGo` は `battle_year_since`、`profileStatsGo` は
その年の `battle_since` を返し、過去ランキング・今の年間ランキング・プロフィールの
年間順位がそれぞれ注記を出す。

入賞称号の付与は、同じ期間のぶんを二重に足さない(`grantCrown`。トランザクションで
`crowns.{id}.latest_period` を見て、今回の期間と同じなら何もしない)。締めの途中で
関数が落ちて同じ期間をもう一度締めても回数は増えない。

### 年間の記録と年間の実績(`profileStatsGo` の `years`)

参拝ログ・おみくじログを暦年(JST)ごとに集計して、年ごとに返す
(`profile_year.go` の `computeProfileYears`、純関数)。参拝のあった年だけを新しい順に。

- `sanpai_count` / `sanpai_days` / `points` / `months`(参拝した月の数)/
  `longest_streak`(**年内の**最長連続。年をまたぐ連続は年ごとに分けて数える)/
  `omikuji_count`
- `closed`: 年が終わっているか。終わっていない年(今年)は途中経過
- `battle_rank` / `points_rank` と値: 年の締めで残した順位(`year_ranks`)。
  締めた年で順位が付いた指標だけ
- `achievements`: 年間の実績15種(`yearBadgeDefs`)。称号と同じく全件返し、
  取ったものに `achieved`。その年のログと年間順位から毎回判定するので保存しない
  (過去の年もログが残っているぶんは出る。おみくじはログを取り始めた後のぶんだけ)

| 実績 | 条件 |
| --- | --- |
| 初詣 / 四二八の日詣で / 年越し詣で | 1月1日 / 4月28日 / 12月31日に参拝 |
| 月参り | 12か月すべてで参拝 |
| 百日詣で / 二百日詣で / 三百日詣で | 年間100 / 200 / 300日参拝 |
| 年間皆勤 | 一年間、毎日参拝(うるう年は366日) |
| ひと月詣で / 百日連続詣で | 年内に30 / 100日連続参拝 |
| 三百六十五度参り / 千度参りの年 | 年間参拝365 / 1000回 |
| おみくじ全種 / その年の強運 | その年に全ての運勢を引いた / 超吉を引いた |
| 年間十傑 | 年間ランキングで10位以内(どちらかの指標) |

表示は `web/components/ProfileYearRecords.vue`(`ProfileStats.vue` の中)。年を
切り替えて見られ、実績は獲得済みだけを「n/15」の分母つきで出す。

## Nostr への投稿(フロントだけ。`web/utils/nostrClient.js`)

参拝・おみくじ(シェア欄の文面)とミニゲームの結果(点数・称号・URL)を、本人の鍵で Nostr に kind:1 で投稿する。
サーバーは関わらない(鍵も連携の情報もサーバーに送らない)。

- 連携: NIP-07(ブラウザ拡張の `window.nostr`)か NIP-46(リモート署名)。NIP-46 は `bunker://…`・NIP-05 を入れるか、
  `nostrconnect://` を作って署名アプリ(Amber・nsec.app など)で読み取る。nostr-tools の `BunkerSigner` を使う
- 連携はこの端末のブラウザの localStorage(`debug-shrine:nostr`)にだけ保存し、「連携を外す」まで使える。
  NIP-46 はこのサイト用に作った鍵(`clientSecret`)と bunker の公開鍵・リレーを保存し、次からはそれで bunker に話す。
  環境(拡張があるか等)で使えるかが変わるので、端末ごとに連携する
- 投稿先: その人のリレーリスト(NIP-65 の kind:10002 の `r` タグのうち `read` でないもの。無ければ kind:3 の content)を、
  よく使われるリレー(`BOOTSTRAP_RELAYS`)から読んで使う(最大 8)。見つからない時だけ `BOOTSTRAP_RELAYS` に送る。
  1 つでも OK が返れば成功。署名した鍵が連携した鍵と違えば送らない
- 画面: `NostrConnect.vue`(マイページの「Nostr 連携」)、`NostrPostButton.vue`(`Share.vue` とミニゲームの結果の
  `MinigameRankLine.vue`)。連携していない時に投稿ボタンを押すと、その場で連携の欄を出し、連携できたらそのまま投稿する
- nostr-tools・@noble・@scure は新しい書き方なので `nuxt.config.js` の `build.transpile` に入れている。
  package.json の exports を webpack 4 が読めないので `nostr-tools/lib/esm/…` を直接 import する
