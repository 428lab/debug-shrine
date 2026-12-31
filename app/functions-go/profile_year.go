// プロフィールの「年間の記録」と年間の実績(アチーブメント)。
//
// 参拝ログ・おみくじログを暦年(JST)ごとに集計し、その年の実績を判定する。
// 称号(badgeDefs)と同じく事実から毎回判定できるので、獲得を保存しない
// (年間ランキングの順位だけは締めのときに users/{id}.year_ranks に残したものを読む)。
// 過去の年もログが残っているぶんは出る(参拝ログは2021年から、おみくじログは
// 記録を始めた #155 以降)。
package gofunctions

import (
	"sort"
	"strconv"
	"time"

	"cloud.google.com/go/firestore"
)

// profileYear は1年ぶんの記録。
type profileYear struct {
	Year int `json:"year"`
	// Closed は年が終わっているか。終わっていない年(今年)は途中経過。
	Closed        bool  `json:"closed"`
	SanpaiCount   int   `json:"sanpai_count"`
	SanpaiDays    int   `json:"sanpai_days"`
	Points        int64 `json:"points"`
	LongestStreak int   `json:"longest_streak"`
	Months        int   `json:"months"`
	OmikujiCount  int   `json:"omikuji_count"`
	// 年間ランキングの順位と値。締め済みで、その指標の順位が付いた年だけ入る。
	BattleRank  int64 `json:"battle_rank,omitempty"`
	BattleValue int64 `json:"battle_value,omitempty"`
	PointsRank  int64 `json:"points_rank,omitempty"`
	PointsValue int64 `json:"points_value,omitempty"`
	// BattleSince は、その年のせんとうりょくが年の途中からの集計のときの開始日
	// ("2026-07-01")。年の全体が集計できていれば空(battleSince)。
	BattleSince string `json:"battle_since,omitempty"`
	// Achievements は年間の実績。称号と同じく全件返し、取ったものに achieved。
	Achievements []profileBadge `json:"achievements"`
}

// yearFacts は年間の実績の判定に使う事実の集合。
type yearFacts struct {
	DaysInYear    int
	SanpaiCount   int
	SanpaiDays    int
	Months        int
	LongestStreak int
	NewYearsDay   bool // 1/1 に参拝
	Lab428Day     bool // 4/28 に参拝
	NewYearsEve   bool // 12/31 に参拝
	OmikujiTiers  map[string]int
	BattleRank    int64
	PointsRank    int64
}

type yearBadgeDef struct {
	ID       string
	Label    string
	Icon     string // FontAwesome 無料版のクラス名(絵文字は使わない。DESIGN.md)
	Desc     string
	Achieved func(yearFacts) bool
}

// omikujiTierNames はおみくじの運勢の全種類(omikuji_data.go の Tier)。
var omikujiTierNames = []string{TierChokichi, TierDaikichi, TierChukichi, TierShokichi, TierSuekichi, TierKyo, TierDaikyo}

// yearTopRank は「年間十傑」の境目。
const yearTopRank = 10

// yearBadgeDefs は年間の実績。年ごとに判定し、表示順もこの順。
// 条件はその年のログと年間ランキングの順位から導けるものに限る。
var yearBadgeDefs = []yearBadgeDef{
	{"y_hatsumode", "初詣", "fa-sun", "元日に参拝", func(f yearFacts) bool { return f.NewYearsDay }},
	{"y_428", "四二八の日詣で", "fa-flask", "4月28日に参拝", func(f yearFacts) bool { return f.Lab428Day }},
	{"y_toshikoshi", "年越し詣で", "fa-bell", "大晦日に参拝", func(f yearFacts) bool { return f.NewYearsEve }},
	{"y_months12", "月参り", "fa-calendar-alt", "12か月すべてで参拝", func(f yearFacts) bool { return f.Months >= 12 }},
	{"y_days100", "百日詣で", "fa-walking", "年間100日参拝", func(f yearFacts) bool { return f.SanpaiDays >= 100 }},
	{"y_days200", "二百日詣で", "fa-hiking", "年間200日参拝", func(f yearFacts) bool { return f.SanpaiDays >= 200 }},
	{"y_days300", "三百日詣で", "fa-route", "年間300日参拝", func(f yearFacts) bool { return f.SanpaiDays >= 300 }},
	{"y_kaikin", "年間皆勤", "fa-award", "一年間、毎日参拝", func(f yearFacts) bool { return f.DaysInYear > 0 && f.SanpaiDays >= f.DaysInYear }},
	{"y_streak30", "ひと月詣で", "fa-fire-alt", "年内に30日連続参拝", func(f yearFacts) bool { return f.LongestStreak >= 30 }},
	{"y_streak100", "百日連続詣で", "fa-meteor", "年内に100日連続参拝", func(f yearFacts) bool { return f.LongestStreak >= 100 }},
	{"y_sanpai365", "三百六十五度参り", "fa-sync-alt", "年間参拝365回", func(f yearFacts) bool { return f.SanpaiCount >= 365 }},
	{"y_sanpai1000", "千度参りの年", "fa-gem", "年間参拝1000回", func(f yearFacts) bool { return f.SanpaiCount >= 1000 }},
	{"y_omikuji_all", "おみくじ全種", "fa-layer-group", "その年に全ての運勢を引いた", func(f yearFacts) bool {
		for _, tier := range omikujiTierNames {
			if f.OmikujiTiers[tier] == 0 {
				return false
			}
		}
		return true
	}},
	{"y_chokichi", "その年の強運", "fa-magic", "その年に超吉を引いた", func(f yearFacts) bool { return f.OmikujiTiers[TierChokichi] >= 1 }},
	{"y_top10", "年間十傑", "fa-trophy", "年間ランキングで10位以内(せんとうりょく・ぽいんとのどちらか)", func(f yearFacts) bool {
		return inYearTop(f.BattleRank) || inYearTop(f.PointsRank)
	}},
}

func inYearTop(rank int64) bool {
	return rank >= 1 && rank <= yearTopRank
}

func computeYearBadges(f yearFacts) []profileBadge {
	badges := make([]profileBadge, 0, len(yearBadgeDefs))
	for _, def := range yearBadgeDefs {
		badges = append(badges, profileBadge{
			ID:       def.ID,
			Label:    def.Label,
			Icon:     def.Icon,
			Desc:     def.Desc,
			Achieved: def.Achieved(f),
		})
	}
	return badges
}

// daysInYear はその年の日数(純関数)。
func daysInYear(year int) int {
	return time.Date(year, 12, 31, 0, 0, 0, 0, time.UTC).YearDay()
}

// computeProfileYears は日別の参拝集計(昇順)・おみくじログ・年間順位から、
// 年ごとの記録を新しい年の順に作る(純関数)。参拝のあった年だけ載せる。
func computeProfileYears(days []sanpaiHistoryDay, omikuji []omikujiLogDoc, ranks map[string]yearRankResult, now time.Time) []profileYear {
	type acc struct {
		year   profileYear
		facts  yearFacts
		months map[string]bool
		// 連続日数の数え上げ用(days は昇順)
		prevDate string
		run      int
	}
	byYear := map[int]*acc{}
	get := func(y int) *acc {
		a, ok := byYear[y]
		if !ok {
			a = &acc{
				year:   profileYear{Year: y},
				facts:  yearFacts{DaysInYear: daysInYear(y), OmikujiTiers: map[string]int{}},
				months: map[string]bool{},
			}
			byYear[y] = a
		}
		return a
	}

	for _, d := range days {
		// Date は "YYYY-MM-DD"(JST)。形が違うものは数えない。
		if len(d.Date) != 10 {
			continue
		}
		y, err := strconv.Atoi(d.Date[:4])
		if err != nil {
			continue
		}
		a := get(y)
		a.year.SanpaiCount += d.Count
		a.year.SanpaiDays++
		a.year.Points += d.Points
		a.months[d.Date[:7]] = true
		switch d.Date[5:] {
		case "01-01":
			a.facts.NewYearsDay = true
		case "04-28":
			a.facts.Lab428Day = true
		case "12-31":
			a.facts.NewYearsEve = true
		}
		// 年をまたぐ連続は、年ごとに分けて数える(1/1 でその年の1日目になる)。
		if a.prevDate != "" && nextDateJST(a.prevDate) == d.Date {
			a.run++
		} else {
			a.run = 1
		}
		a.prevDate = d.Date
		if a.run > a.year.LongestStreak {
			a.year.LongestStreak = a.run
		}
	}

	// おみくじは参拝のあった年のぶんだけ数える(参拝ゼロでおみくじだけの年は出さない)。
	for _, o := range omikuji {
		if o.Tier == "" || o.Timestamp.IsZero() {
			continue
		}
		a, ok := byYear[o.Timestamp.In(jstLocation).Year()]
		if !ok {
			continue
		}
		a.year.OmikujiCount++
		a.facts.OmikujiTiers[o.Tier]++
	}

	thisYear := now.In(jstLocation).Year()
	years := make([]profileYear, 0, len(byYear))
	for y, a := range byYear {
		a.year.Closed = y < thisYear
		yearStart := time.Date(y, 1, 1, 0, 0, 0, 0, jstLocation)
		a.year.BattleSince = battleSince(yearStart, yearStart.AddDate(1, 0, 0))
		a.year.Months = len(a.months)
		if r, ok := ranks[strconv.Itoa(y)]; ok {
			a.year.BattleRank, a.year.BattleValue = r.BattleRank, r.BattleValue
			a.year.PointsRank, a.year.PointsValue = r.PointsRank, r.PointsValue
		}
		a.facts.SanpaiCount = a.year.SanpaiCount
		a.facts.SanpaiDays = a.year.SanpaiDays
		a.facts.Months = a.year.Months
		a.facts.LongestStreak = a.year.LongestStreak
		a.facts.BattleRank = a.year.BattleRank
		a.facts.PointsRank = a.year.PointsRank
		a.year.Achievements = computeYearBadges(a.facts)
		years = append(years, a.year)
	}
	sort.Slice(years, func(i, j int) bool { return years[i].Year > years[j].Year })
	return years
}

// readYearRanks は users/{id}.year_ranks(年間ランキングの締めで残した順位)を読む。
// 無い・形が違うものは無視する。
func readYearRanks(userDoc *firestore.DocumentSnapshot) map[string]yearRankResult {
	out := map[string]yearRankResult{}
	v, err := userDoc.DataAt("year_ranks")
	if err != nil {
		return out
	}
	m, ok := v.(map[string]interface{})
	if !ok {
		return out
	}
	for year, raw := range m {
		fields, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		var r yearRankResult
		r.BattleRank, _ = fields["battle_rank"].(int64)
		r.BattleValue, _ = fields["battle_value"].(int64)
		r.PointsRank, _ = fields["points_rank"].(int64)
		r.PointsValue, _ = fields["points_value"].(int64)
		out[year] = r
	}
	return out
}
