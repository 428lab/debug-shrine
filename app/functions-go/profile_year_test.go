package gofunctions

import (
	"testing"
	"time"
)

func yearBadge(t *testing.T, y profileYear, id string) bool {
	t.Helper()
	for _, b := range y.Achievements {
		if b.ID == id {
			return b.Achieved
		}
	}
	t.Fatalf("実績 %s が無い", id)
	return false
}

func TestComputeProfileYears(t *testing.T) {
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, jstLocation)
	days := []sanpaiHistoryDay{
		{Date: "2025-12-31", Count: 1, Points: 5},
		// 年をまたぐ連続(12/31 → 1/1)は、年ごとに分けて数える。
		{Date: "2026-01-01", Count: 2, Points: 10},
		{Date: "2026-01-02", Count: 1, Points: 3},
		{Date: "2026-04-28", Count: 1, Points: 7},
		{Date: "2026-12-31", Count: 3, Points: 30},
		{Date: "2027-01-01", Count: 1, Points: 4},
	}
	omikuji := []omikujiLogDoc{
		{Tier: TierChokichi, Timestamp: time.Date(2026, 6, 1, 12, 0, 0, 0, jstLocation)},
		{Tier: TierDaikyo, Timestamp: time.Date(2026, 6, 2, 12, 0, 0, 0, jstLocation)},
		// UTC では 2026/12/31 だが日本時間では 2027/1/1。
		{Tier: TierDaikichi, Timestamp: time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC)},
		// 参拝の無い年のおみくじは、年ごとの記録に出さない。
		{Tier: TierKyo, Timestamp: time.Date(2024, 3, 3, 12, 0, 0, 0, jstLocation)},
	}
	ranks := map[string]yearRankResult{
		"2026": {BattleRank: 12, BattleValue: 900, PointsRank: 3, PointsValue: 50},
	}

	years := computeProfileYears(days, omikuji, ranks, now)
	if len(years) != 3 || years[0].Year != 2027 || years[1].Year != 2026 || years[2].Year != 2025 {
		t.Fatalf("参拝のあった年を新しい順に: %+v", years)
	}

	y26 := years[1]
	if !y26.Closed || y26.SanpaiCount != 7 || y26.SanpaiDays != 4 || y26.Points != 50 {
		t.Errorf("2026年の集計が違う: %+v", y26)
	}
	if y26.Months != 3 {
		t.Errorf("参拝した月の数 = %d, want 3(1月・4月・12月)", y26.Months)
	}
	if y26.LongestStreak != 2 {
		t.Errorf("年内の最長連続 = %d, want 2(1/1〜1/2。前年の12/31は数えない)", y26.LongestStreak)
	}
	if y26.OmikujiCount != 2 {
		t.Errorf("2026年のおみくじ = %d, want 2", y26.OmikujiCount)
	}
	if y26.BattleRank != 12 || y26.PointsRank != 3 || y26.PointsValue != 50 {
		t.Errorf("年間順位が入っていない: %+v", y26)
	}
	for id, want := range map[string]bool{
		"y_hatsumode":   true,
		"y_428":         true,
		"y_toshikoshi":  true,
		"y_months12":    false,
		"y_days100":     false,
		"y_kaikin":      false,
		"y_streak30":    false,
		"y_sanpai365":   false,
		"y_omikuji_all": false,
		"y_chokichi":    true,
		"y_top10":       true, // ぽいんと3位
	} {
		if got := yearBadge(t, y26, id); got != want {
			t.Errorf("2026年の %s = %v, want %v", id, got, want)
		}
	}

	y27 := years[0]
	if y27.Closed {
		t.Error("今年はまだ終わっていない")
	}
	if y27.OmikujiCount != 1 {
		t.Errorf("日本時間で数える。2027年のおみくじ = %d, want 1", y27.OmikujiCount)
	}
	if !yearBadge(t, y27, "y_hatsumode") || yearBadge(t, y27, "y_top10") {
		t.Errorf("2027年の実績が違う: %+v", y27.Achievements)
	}
	if y27.BattleRank != 0 || y27.PointsRank != 0 {
		t.Errorf("締めていない年に順位は無い: %+v", y27)
	}

	y25 := years[2]
	if y25.SanpaiDays != 1 || !yearBadge(t, y25, "y_toshikoshi") || yearBadge(t, y25, "y_hatsumode") {
		t.Errorf("2025年が違う: %+v", y25)
	}
}

func TestComputeProfileYears_FullYear(t *testing.T) {
	// 2028年(うるう年)を毎日1回ずつ参拝。
	var days []sanpaiHistoryDay
	d := time.Date(2028, 1, 1, 0, 0, 0, 0, jstLocation)
	for d.Year() == 2028 {
		days = append(days, sanpaiHistoryDay{Date: d.Format("2006-01-02"), Count: 1, Points: 1})
		d = d.AddDate(0, 0, 1)
	}
	var omikuji []omikujiLogDoc
	for i, tier := range omikujiTierNames {
		omikuji = append(omikuji, omikujiLogDoc{Tier: tier, Timestamp: time.Date(2028, 2, 1+i, 12, 0, 0, 0, jstLocation)})
	}
	years := computeProfileYears(days, omikuji, nil, time.Date(2029, 1, 1, 9, 0, 0, 0, jstLocation))
	if len(years) != 1 {
		t.Fatalf("years = %+v", years)
	}
	y := years[0]
	if y.SanpaiDays != 366 || y.LongestStreak != 366 || y.Months != 12 {
		t.Errorf("うるう年の集計が違う: days=%d streak=%d months=%d", y.SanpaiDays, y.LongestStreak, y.Months)
	}
	for _, id := range []string{"y_hatsumode", "y_428", "y_toshikoshi", "y_months12", "y_days100", "y_days200", "y_days300",
		"y_kaikin", "y_streak30", "y_streak100", "y_sanpai365", "y_omikuji_all", "y_chokichi"} {
		if !yearBadge(t, y, id) {
			t.Errorf("%s が取れていない", id)
		}
	}
	if yearBadge(t, y, "y_sanpai1000") || yearBadge(t, y, "y_top10") {
		t.Error("取れていないはずの実績が取れている")
	}

	// 1日欠けたら皆勤ではない(366日の年に365日)。
	years = computeProfileYears(days[1:], nil, nil, time.Date(2029, 1, 1, 9, 0, 0, 0, jstLocation))
	if yearBadge(t, years[0], "y_kaikin") {
		t.Error("うるう年に365日では皆勤にならない")
	}
}

func TestComputeProfileYears_Empty(t *testing.T) {
	years := computeProfileYears(nil, nil, nil, time.Now())
	if years == nil || len(years) != 0 {
		t.Errorf("参拝が無ければ空配列(null ではない): %#v", years)
	}
}

func TestYearBadgeDefs(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range yearBadgeDefs {
		if d.ID == "" || seen[d.ID] {
			t.Errorf("ID が空・重複: %q", d.ID)
		}
		seen[d.ID] = true
		if d.Label == "" || d.Desc == "" || len(d.Icon) < 4 || d.Icon[:3] != "fa-" {
			t.Errorf("%s のラベル・説明・アイコンが足りない: %+v", d.ID, d)
		}
	}
	if daysInYear(2026) != 365 || daysInYear(2028) != 366 {
		t.Error("年の日数が違う")
	}
}
