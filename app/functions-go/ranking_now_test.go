package gofunctions

import (
	"os"
	"time"
)

// RANKING_TEST_NOW(RFC3339)を指定すると、rankingUpdateGo が期間の判定に使う
// 現在時刻を差し替えてテスト全体を流せる。年明け・月初など、実時刻では待たないと
// 通らない経路(初回実行での前年の締めなど)を他のテストと一緒に確かめるため。
//
//	RANKING_TEST_NOW=2027-01-01T00:30:00+09:00 go test ./...
func init() {
	v := os.Getenv("RANKING_TEST_NOW")
	if v == "" {
		return
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		panic("RANKING_TEST_NOW: " + err.Error())
	}
	rankingNow = func() time.Time { return t }
}
