package gofunctions

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMgHistoryWeekKeys(t *testing.T) {
	// 2026-10-14 は水曜(JST)。今週の月曜は 10-12
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, jst)
	keys := mgHistoryWeekKeys(now, 3)
	want := []string{"2026-09-28", "2026-10-05", "2026-10-12"}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("keys=%v want %v", keys, want)
		}
	}
}

// Firestore エミュレータが必要。
func TestMinigame_History(t *testing.T) {
	client := emulatorClient(t)
	ctx := context.Background()
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, jst)
	ids := []string{"mgh-1", "mgh-2", "mgh-3"}
	for _, id := range ids {
		if _, err := client.Collection("users").Doc(id).Set(ctx, map[string]interface{}{"screen_name": id + "-name"}); err != nil {
			t.Fatal(err)
		}
	}
	put := func(board, week, id string, score int64) {
		ref := client.Collection("minigame_boards").Doc(mgBoardDocID(board, "w"+week)).Collection("scores").Doc(id)
		if _, err := ref.Set(ctx, map[string]interface{}{"score": score, "updated_at": now}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ref.Delete(context.Background()) })
	}
	t.Cleanup(func() {
		for _, id := range ids {
			client.Collection("users").Doc(id).Delete(context.Background())
		}
	})
	// 2 週前: 1 位(3 人中)。今週: 3 位(3 人中)。韋駝天は遊んでいない。12 週より前は出ない
	put("typo", "2026-09-28", "mgh-1", 500)
	put("typo", "2026-09-28", "mgh-2", 400)
	put("typo", "2026-09-28", "mgh-3", 300)
	put("typo", "2026-10-12", "mgh-1", 100)
	put("typo", "2026-10-12", "mgh-2", 900)
	put("typo", "2026-10-12", "mgh-3", 800)
	put("typo", "2026-06-01", "mgh-1", 999)

	rec := httptest.NewRecorder()
	if err := runMinigameHistory(ctx, rec, client, "mgh-1-name", now); err != nil {
		t.Fatal(err)
	}
	m := decodeMgResp(t, rec)
	boards := m["boards"].([]interface{})
	if len(boards) != 1 {
		t.Fatalf("boards=%v", boards)
	}
	b := boards[0].(map[string]interface{})
	weeks := b["weeks"].([]interface{})
	if b["board"] != "typo" || len(weeks) != 2 {
		t.Fatalf("board=%v", b)
	}
	w0, w1 := weeks[0].(map[string]interface{}), weeks[1].(map[string]interface{})
	if w0["week"] != "2026-09-28" || w0["score"].(float64) != 500 || w0["rank"].(float64) != 1 || w0["entrants"].(float64) != 3 {
		t.Fatalf("w0=%v", w0)
	}
	if w1["week"] != "2026-10-12" || w1["score"].(float64) != 100 || w1["rank"].(float64) != 3 {
		t.Fatalf("w1=%v", w1)
	}

	// 知らない人は空
	rec = httptest.NewRecorder()
	if err := runMinigameHistory(ctx, rec, client, "nobody", now); err != nil {
		t.Fatal(err)
	}
	if bs := decodeMgResp(t, rec)["boards"].([]interface{}); len(bs) != 0 {
		t.Fatalf("nobody: %v", bs)
	}
}
