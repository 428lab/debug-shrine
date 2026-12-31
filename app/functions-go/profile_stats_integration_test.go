package gofunctions

import (
	"cloud.google.com/go/firestore"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

// Firestore エミュレータが必要(FIRESTORE_EMULATOR_HOST 未設定時は自動スキップ)。

func TestProfileStats_Basic(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()

	uid := "profile-stats-test-user-1"
	userRef := client.Collection("users").Doc(uid)
	if _, err := userRef.Set(ctx, map[string]interface{}{
		"screen_name": "stats-tester",
		// level ではなく total からレベルを引き直す(#215)。
		// 250 は Lv12 の範囲(218 < total <= 281)。
		"status": map[string]interface{}{"level": int64(12), "total": int64(250)},
	}); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	t.Cleanup(func() {
		for _, sub := range []string{"sanpai_logs", "omikuji_logs"} {
			iter := userRef.Collection(sub).Documents(context.Background())
			for {
				doc, err := iter.Next()
				if err != nil {
					break
				}
				doc.Ref.Delete(context.Background())
			}
		}
		userRef.Delete(context.Background())
	})

	now := time.Date(2026, 7, 10, 12, 0, 0, 0, jstLocation)
	// 3日連続(7/8,7/9,7/10) + 離れた1日(7/1)
	seedSanpaiLog(t, userRef, time.Date(2026, 7, 8, 9, 0, 0, 0, jstLocation), 5)
	seedSanpaiLog(t, userRef, time.Date(2026, 7, 9, 9, 0, 0, 0, jstLocation), 5)
	seedSanpaiLog(t, userRef, time.Date(2026, 7, 10, 9, 0, 0, 0, jstLocation), 5)
	seedSanpaiLog(t, userRef, time.Date(2026, 7, 1, 9, 0, 0, 0, jstLocation), 5)
	// おみくじログ: 大凶1回
	if _, _, err := userRef.Collection("omikuji_logs").Add(ctx, map[string]interface{}{
		"entry_id": "daikyo-001", "tier": "大凶", "timestamp": now,
	}); err != nil {
		t.Fatalf("seed omikuji_log: %v", err)
	}

	rec := httptest.NewRecorder()
	if err := runProfileStats(ctx, rec, client, "stats-tester", now); err != nil {
		t.Fatalf("runProfileStats: %v", err)
	}
	var resp profileStatsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v (body=%s)", err, rec.Body.String())
	}

	if resp.Sanpai.TotalCount != 4 || resp.Sanpai.TotalPoints != 20 {
		t.Errorf("sanpai totals = %+v, want count=4 points=20", resp.Sanpai)
	}
	if resp.Sanpai.FirstSanpai != "2026-07-01" {
		t.Errorf("first_sanpai = %q, want 2026-07-01", resp.Sanpai.FirstSanpai)
	}
	if resp.Sanpai.CurrentStreak != 3 || resp.Sanpai.LongestStreak != 3 {
		t.Errorf("streaks = %d/%d, want 3/3", resp.Sanpai.CurrentStreak, resp.Sanpai.LongestStreak)
	}
	if resp.Omikuji.TotalCount != 1 || resp.Omikuji.Tiers["大凶"] != 1 {
		t.Errorf("omikuji = %+v", resp.Omikuji)
	}
	if resp.Level != 12 {
		t.Errorf("level = %d, want 12", resp.Level)
	}
	achieved := map[string]bool{}
	for _, b := range resp.Badges {
		achieved[b.ID] = b.Achieved
	}
	if !achieved["hatsumode"] || !achieved["streak3"] || !achieved["lv10"] || !achieved["daikyo"] {
		t.Errorf("expected badges not achieved: %+v", achieved)
	}
	if achieved["sanpai10"] || achieved["daikyo3"] {
		t.Errorf("unexpected badges achieved: %+v", achieved)
	}
	// 年ごとの記録(年間順位はまだ無い)。
	if len(resp.Years) != 1 {
		t.Fatalf("years = %+v, want 2026年の1件", resp.Years)
	}
	y := resp.Years[0]
	if y.Year != 2026 || y.Closed || y.SanpaiCount != 4 || y.SanpaiDays != 4 || y.Points != 20 ||
		y.LongestStreak != 3 || y.Months != 1 || y.OmikujiCount != 1 {
		t.Errorf("2026年の記録が違う: %+v", y)
	}
	if y.BattleRank != 0 || y.PointsRank != 0 {
		t.Errorf("締めていない年に順位は無い: %+v", y)
	}
	if len(y.Achievements) != len(yearBadgeDefs) {
		t.Errorf("年間の実績は全件返す: %d", len(y.Achievements))
	}

	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=60, s-maxage=300, stale-while-revalidate=600" {
		t.Errorf("Cache-Control = %q", got)
	}

	// 年間ランキングの締めで順位が残ると、その年の記録に載り、10位以内なら実績になる。
	if _, err := userRef.Set(ctx, map[string]interface{}{
		"year_ranks": map[string]interface{}{"2026": map[string]interface{}{
			"battle_rank": int64(0), "battle_value": int64(0), "points_rank": int64(7), "points_value": int64(20),
		}},
	}, firestore.MergeAll); err != nil {
		t.Fatalf("seed year_ranks: %v", err)
	}
	rec = httptest.NewRecorder()
	if err := runProfileStats(ctx, rec, client, "stats-tester", time.Date(2027, 1, 1, 9, 0, 0, 0, jstLocation)); err != nil {
		t.Fatalf("runProfileStats (翌年): %v", err)
	}
	var next profileStatsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &next); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(next.Years) != 1 || !next.Years[0].Closed || next.Years[0].PointsRank != 7 || next.Years[0].PointsValue != 20 {
		t.Fatalf("締めた年の順位が載っていない: %+v", next.Years)
	}
	top10 := false
	for _, a := range next.Years[0].Achievements {
		if a.ID == "y_top10" {
			top10 = a.Achieved
		}
	}
	if !top10 {
		t.Error("年間7位なら年間十傑が付くべき")
	}

	// 未登録ユーザーは404
	rec = httptest.NewRecorder()
	if err := runProfileStats(ctx, rec, client, "no-such-user-stats", now); err != nil {
		t.Fatalf("runProfileStats unknown: %v", err)
	}
	if rec.Code != 404 {
		t.Errorf("unknown user status = %d, want 404", rec.Code)
	}
}

// おみくじを引くと omikuji_logs が書かれる(profileStatsGoのデータ源になる)ことの確認。
func TestOmikuji_WritesLog(t *testing.T) {
	client := emulatorClient(t)
	mockKuda(t)
	ctx := context.Background()
	t.Setenv("OMIKUJI_COOLDOWN_SECONDS", "3600")

	uid := "omikuji-log-test-user-1"
	userRef := client.Collection("users").Doc(uid)
	if _, err := userRef.Set(ctx, map[string]interface{}{"screen_name": "log-tester"}); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	t.Cleanup(func() {
		iter := userRef.Collection("omikuji_logs").Documents(context.Background())
		for {
			doc, err := iter.Next()
			if err != nil {
				break
			}
			doc.Ref.Delete(context.Background())
		}
		userRef.Delete(context.Background())
	})

	rec := httptest.NewRecorder()
	if err := runOmikuji(ctx, rec, client, omikujiRequestBody{GithubID: uid}); err != nil {
		t.Fatalf("runOmikuji: %v", err)
	}
	docs, err := userRef.Collection("omikuji_logs").Documents(ctx).GetAll()
	if err != nil {
		t.Fatalf("read omikuji_logs: %v", err)
	}
	if len(docs) != 1 {
		t.Fatalf("omikuji_logs count = %d, want 1", len(docs))
	}
	data := docs[0].Data()
	if data["tier"] == "" || data["entry_id"] == "" || data["timestamp"] == nil {
		t.Errorf("omikuji_log fields missing: %v", data)
	}
	if batches, ok := data["entropy_batches"].([]interface{}); !ok || len(batches) == 0 {
		t.Errorf("omikuji_log entropy_batches missing: %v", data["entropy_batches"])
	}
}
