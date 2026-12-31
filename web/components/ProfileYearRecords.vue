<template>
  <div>
    <div class="year-head mt-3 mb-1">
      <span class="stats-sub">年間の記録</span>
      <!-- 年の切替。新しい年から並ぶ。1年ぶんしか無ければ年の表示だけ -->
      <div v-if="years.length > 1" class="year-list">
        <button
          v-for="y in years"
          :key="y.year"
          type="button"
          class="year-btn"
          :class="{ active: y.year === selected.year }"
          @click="selectedYear = y.year"
        >
          {{ y.year }}年
        </button>
      </div>
      <span v-else class="year-only">{{ selected.year }}年</span>
      <span v-if="!selected.closed" class="year-progress">途中経過</span>
    </div>

    <div class="tiles">
      <div class="tile">
        <div class="tile-value">{{ selected.sanpai_count.toLocaleString() }}</div>
        <div class="tile-label">参拝</div>
      </div>
      <div class="tile">
        <div class="tile-value">{{ selected.sanpai_days }}<span class="tile-unit">日</span></div>
        <div class="tile-label">参拝した日</div>
      </div>
      <div class="tile">
        <div class="tile-value">{{ selected.longest_streak }}<span class="tile-unit">日</span></div>
        <div class="tile-label">年内の最長連続</div>
      </div>
      <div class="tile">
        <div class="tile-value">{{ selected.points.toLocaleString() }}<span class="tile-unit">pt</span></div>
        <div class="tile-label">獲得ぽいんと</div>
      </div>
    </div>

    <!-- 年間ランキングの確定順位(締めた年で、順位が付いた指標だけ) -->
    <div v-if="ranks.length > 0" class="badges mt-2">
      <span v-for="r in ranks" :key="r.key" class="badge-chip rank-chip" :title="r.title">
        <i class="fas fa-fw" :class="r.icon"></i>
        年間{{ r.label }} {{ r.rank }}位<span v-if="r.note" class="rank-note">{{ r.note }}</span>
      </span>
    </div>

    <!-- 年間の実績(称号と同じく獲得済みだけ。分母は全種数) -->
    <template v-if="achieved.length > 0">
      <div class="stats-sub mt-2 mb-1">
        {{ selected.year }}年の実績
        <span class="ms-1">{{ achieved.length }}/{{ selected.achievements.length }}</span>
      </div>
      <div class="badges">
        <span v-for="a in achieved" :key="a.id" class="badge-chip year-chip" :title="a.desc">
          <i class="fas fa-fw" :class="a.icon"></i>
          {{ a.label }}
        </span>
      </div>
    </template>
  </div>
</template>

<script>
// 年ごとの参拝の記録と、年間の実績(profileStatsGo の years)。
// 親(ProfileStats)が years が1件以上あるときだけ描く。
export default {
  props: {
    // 新しい年の順。1件以上
    years: { type: Array, required: true },
  },
  data() {
    return {
      // 未選択(null)なら一番新しい年
      selectedYear: null,
    };
  },
  computed: {
    selected() {
      return this.years.find((y) => y.year === this.selectedYear) || this.years[0];
    },
    achieved() {
      return (this.selected.achievements || []).filter((a) => a.achieved);
    },
    ranks() {
      const y = this.selected;
      const out = [];
      if (y.battle_rank) {
        out.push({
          key: "battle",
          label: "せんとうりょく",
          icon: "fa-fist-raised",
          rank: y.battle_rank,
          // ホバーできない端末でも分かるよう、途中からの集計は文字でも出す
          note: y.battle_since ? `(${this.sinceLabel(y.battle_since)}以降)` : "",
          title:
            `${y.year}年に伸びたせんとうりょく ${(y.battle_value || 0).toLocaleString()} bp` +
            (y.battle_since ? `(${this.sinceLabel(y.battle_since)}以降の集計)` : ""),
        });
      }
      if (y.points_rank) {
        out.push({
          key: "points",
          label: "ぽいんと",
          icon: "fa-coins",
          rank: y.points_rank,
          title: `${y.year}年に獲得したぽいんと ${(y.points_value || 0).toLocaleString()} pt`,
        });
      }
      return out;
    },
  },
  watch: {
    // 別の人のプロフィールへ移ったら、選んでいた年を持ち越さない。
    years() {
      this.selectedYear = null;
    },
  },
  methods: {
    // "2026-07-01" → "7月1日"
    sinceLabel(since) {
      const [, m, d] = since.split("-").map(Number);
      return `${m}月${d}日`;
    },
  },
};
</script>

<style scoped>
.stats-sub {
  color: var(--color-text-muted);
  font-size: 0.85rem;
}
.year-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.year-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.year-btn {
  background: transparent;
  border: 1px solid var(--color-surface-border);
  border-radius: 0.5rem;
  color: var(--color-text-muted);
  padding: 2px 10px;
  font-size: 0.8rem;
}
.year-btn:hover {
  color: var(--color-text);
}
.year-btn.active {
  background: rgba(255, 196, 120, 0.15);
  border-color: rgba(255, 196, 120, 0.6);
  color: var(--color-text);
  font-weight: 700;
}
.year-only {
  font-size: 0.85rem;
  font-weight: 700;
}
.year-progress {
  color: var(--color-text-muted);
  font-size: 0.75rem;
  border: 1px solid var(--color-surface-border);
  border-radius: 999px;
  padding: 0 8px;
}

/* 数値タイル・チップは「参拝の記録」(ProfileStats)と同じ見た目に揃える */
.tiles {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(130px, 1fr));
  gap: 10px;
}
.tile {
  background: rgba(255, 255, 255, 0.05);
  border-radius: 8px;
  padding: 10px 12px;
  text-align: center;
}
.tile-value {
  font-size: 1.5rem;
  font-weight: 800;
  line-height: 1.2;
}
.tile-unit {
  font-size: 0.9rem;
  font-weight: 400;
  margin-left: 1px;
}
.tile-label {
  color: var(--color-text-muted);
  font-size: 0.8rem;
  margin-top: 2px;
}
.badges {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.badge-chip {
  background: rgba(255, 196, 120, 0.12);
  border: 1px solid rgba(255, 196, 120, 0.4);
  border-radius: 999px;
  padding: 3px 10px;
  font-size: 0.85rem;
  white-space: nowrap;
}
.rank-note {
  color: var(--color-text-muted);
  font-size: 0.75rem;
  margin-left: 2px;
}
.badge-chip.rank-chip {
  background: rgba(255, 255, 255, 0.06);
  border-color: rgba(255, 255, 255, 0.15);
}
</style>
