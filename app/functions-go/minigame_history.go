// ミニゲームの週ごとの記録(グラフ用)。GET minigameGo?history=1&user={screen_name}
//
// 1 回ごとの記録は持っていないので、週間ランキング(minigame_boards/{board}__w{月曜}/scores)に
// 残っている「その週のベスト」から作る。順位は今の時点で数える(自分より高い人の数 + 1)。
// 週が終わった後に点は変わらないので、過去の週の順位も週末の順位と同じ。
package gofunctions

import (
	"context"
	"net/http"
	"sync"
	"time"

	"cloud.google.com/go/firestore"
	"cloud.google.com/go/firestore/apiv1/firestorepb"
)

// mgHistoryWeeks は遡る週の数(今週を含む)。
const mgHistoryWeeks = 12

type mgWeekRecord struct {
	Week     string `json:"week"` // 週の月曜(日本時間)YYYY-MM-DD
	Score    int64  `json:"score"`
	Rank     int64  `json:"rank"`
	Entrants int64  `json:"entrants"` // その週に記録を出した人数
}

type mgBoardHistory struct {
	Board string         `json:"board"`
	Weeks []mgWeekRecord `json:"weeks"` // 古い順。遊んでいない週は入らない
}

// mgHistoryWeekKeys は今週から n 週前までの週キー(古い順)。
func mgHistoryWeekKeys(now time.Time, n int) []string {
	keys := make([]string, n)
	for i := 0; i < n; i++ {
		_, _, wk, _ := periodBounds(now.AddDate(0, 0, -7*(n-1-i)))
		keys[i] = wk
	}
	return keys
}

func runMinigameHistory(ctx context.Context, w http.ResponseWriter, client *firestore.Client, screenName string, now time.Time) error {
	user, err := findUserByScreenName(ctx, client, screenName)
	if err != nil {
		return err
	}
	resp := map[string]interface{}{"status": "success", "boards": []mgBoardHistory{}}
	if user == nil {
		writeJSON(w, http.StatusOK, resp)
		return nil
	}
	id := user.Ref.ID
	weeks := mgHistoryWeekKeys(now, mgHistoryWeeks)
	boards := mgBoards()
	refs := make([]*firestore.DocumentRef, 0, len(boards)*len(weeks))
	for _, b := range boards {
		for _, wk := range weeks {
			refs = append(refs, client.Collection("minigame_boards").Doc(mgBoardDocID(b, "w"+wk)).Collection("scores").Doc(id))
		}
	}
	snaps, err := client.GetAll(ctx, refs)
	if err != nil {
		return err
	}

	type slot struct{ b, i int }
	recs := make([][]mgWeekRecord, len(boards))
	var found []slot
	for bi := range boards {
		recs[bi] = make([]mgWeekRecord, len(weeks))
		for wi, wk := range weeks {
			s := snaps[bi*len(weeks)+wi]
			if !s.Exists() {
				continue
			}
			v, _ := s.DataAt("score")
			n, _ := v.(int64)
			recs[bi][wi] = mgWeekRecord{Week: wk, Score: n}
			found = append(found, slot{bi, wi})
		}
	}

	// 順位と人数は集計クエリ(遊んだ週の数 × 2 回)。並べて投げる
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	sem := make(chan struct{}, 8)
	for _, f := range found {
		f := f
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			r := &recs[f.b][f.i]
			scores := client.Collection("minigame_boards").Doc(mgBoardDocID(boards[f.b], "w"+r.Week)).Collection("scores")
			res, err := scores.NewAggregationQuery().WithCount("n").Get(ctx)
			if err == nil {
				if v, ok := res["n"].(*firestorepb.Value); ok {
					r.Entrants = v.GetIntegerValue()
				}
				r.Rank, err = mgRankOf(ctx, client, boards[f.b], "w"+r.Week, r.Score)
			}
			if err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}

	out := []mgBoardHistory{}
	for bi, b := range boards {
		h := mgBoardHistory{Board: b, Weeks: []mgWeekRecord{}}
		for _, r := range recs[bi] {
			if r.Week != "" {
				h.Weeks = append(h.Weeks, r)
			}
		}
		if len(h.Weeks) > 0 {
			out = append(out, h)
		}
	}
	resp["boards"] = out
	resp["weeks"] = weeks
	w.Header().Set("Cache-Control", "public, max-age=60, s-maxage=300")
	writeJSON(w, http.StatusOK, resp)
	return nil
}
