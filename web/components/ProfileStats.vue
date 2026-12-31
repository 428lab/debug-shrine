<template>
  <div class="profile-stats p-3 rounded">
    <div class="d-flex justify-content-between align-items-center flex-wrap mb-2">
      <h2 class="stats-title fs-6 mb-0"><i class="fas fa-fw fa-chart-bar"></i> 参拝の記録</h2>
    </div>

    <div v-if="state === 'loading'" class="stats-sub py-3">
      記録を紐解いています<span class="dots"></span>
    </div>
    <div v-else-if="state === 'error'" class="py-2">
      <span class="notice-danger"><i class="fas fa-fw fa-exclamation-triangle"></i> 記録を読み込めませんでした。</span>
      <button class="btn btn-sm btn-outline-light mt-2" @click="fetchStats">
        再読み込み
      </button>
    </div>
    <template v-else>
      <!-- 数値タイル -->
      <div class="tiles">
        <div class="tile">
          <div class="tile-value">{{ stats.sanpai.total_count.toLocaleString() }}</div>
          <div class="tile-label">累計参拝</div>
        </div>
        <div class="tile">
          <div class="tile-value">
            {{ stats.sanpai.current_streak
            }}<span class="tile-unit">日</span>
            <span v-if="stats.sanpai.current_streak >= 3"><i class="fas fa-fire streak-fire"></i></span>
          </div>
          <div class="tile-label">連続参拝中</div>
        </div>
        <div class="tile">
          <div class="tile-value">{{ stats.sanpai.longest_streak }}<span class="tile-unit">日</span></div>
          <div class="tile-label">最長ストリーク</div>
        </div>
        <div class="tile">
          <div class="tile-value tile-date">{{ stats.sanpai.first_sanpai || "-" }}</div>
          <div class="tile-label">初参拝</div>
        </div>
      </div>

      <!-- ランキング1〜3位の称号(金・銀・銅に塗り分け)。獲得回数つきで、通常の称号より先に見せる -->
      <template v-if="crowns.length > 0">
        <div class="stats-sub mt-3 mb-1">ランキング入賞</div>
        <div class="badges">
          <span
            v-for="c in crowns"
            :key="c.id"
            class="badge-chip crown-chip"
            :class="'crown-place-' + (c.place || 1)"
            :title="c.desc + '(最新: ' + c.latest_period + ')'"
          >
            <i class="fas fa-fw" :class="c.icon"></i>
            {{ c.label }}
            <span v-if="c.count > 1" class="crown-count">×{{ c.count }}</span>
          </span>
        </div>
      </template>

      <!-- 称号(獲得済みのみ表示。分母は全種数で「まだ先がある」ことは示す) -->
      <template v-if="achievedBadges.length > 0">
        <div class="stats-sub mt-3 mb-1">
          称号 <span class="ms-1">{{ achievedBadges.length }}/{{ stats.badges.length }}</span>
        </div>
        <div class="badges">
          <span
            v-for="b in achievedBadges"
            :key="b.id"
            class="badge-chip"
            :title="b.desc"
          >
            <i v-if="b.icon" class="fas fa-fw" :class="b.icon"></i
            ><span v-else>{{ b.emoji }}</span>
            {{ b.label }}
          </span>
        </div>
      </template>

      <!-- ミニゲームの実績(minigameGo が記録。称号と同じく獲得済みだけ、分母は全種数) -->
      <template v-if="achievedMinigame.length > 0">
        <div class="stats-sub mt-3 mb-1">
          ミニゲーム <span class="ms-1">{{ achievedMinigame.length }}/{{ stats.minigame.length }}</span>
        </div>
        <div class="badges">
          <span
            v-for="a in achievedMinigame"
            :key="a.id"
            class="badge-chip minigame-chip"
            :title="a.desc"
          >
            <i class="fas fa-fw" :class="a.icon"></i>
            {{ a.label }}
          </span>
        </div>
      </template>

      <!-- 年ごとの記録と年間の実績(参拝のあった年があるときだけ) -->
      <!-- key: 別の人のプロフィールへ移ったら、選んでいた年を持ち越さない -->
      <ProfileYearRecords v-if="years.length > 0" :key="screenName" :years="years" />

      <!-- おみくじ統計(記録があるときだけ) -->
      <template v-if="stats.omikuji.total_count > 0">
        <div class="stats-sub mt-3 mb-1">
          おみくじ {{ stats.omikuji.total_count }}回
        </div>
        <div class="badges">
          <span
            v-for="tier in tierOrder"
            v-if="stats.omikuji.tiers[tier]"
            :key="tier"
            class="badge-chip tier-chip"
          >
            {{ tierEmoji[tier] }} {{ tier }} ×{{ stats.omikuji.tiers[tier] }}
          </span>
        </div>
      </template>
    </template>
  </div>
</template>

<script>
// ポートフォリオ用の参拝統計(累計・ストリーク・称号・年間の記録・おみくじ統計)。
// データ源は profileStatsGo(sanpai_logs / omikuji_logs の集計)。
import ProfileYearRecords from "@/components/ProfileYearRecords";

export default {
  components: { ProfileYearRecords },
  props: {
    screenName: { type: String, required: true },
  },
  data() {
    return {
      state: "loading", // loading | loaded | error
      stats: null,
      tierOrder: ["超吉", "大吉", "中吉", "小吉", "末吉", "凶", "大凶"],
      tierEmoji: {
        超吉: "🌟",
        大吉: "🎉",
        中吉: "😊",
        小吉: "🙂",
        末吉: "😌",
        凶: "😰",
        大凶: "💀",
      },
    };
  },
  computed: {
    achievedBadges() {
      return this.stats.badges.filter((b) => b.achieved);
    },
    achievedMinigame() {
      return (this.stats.minigame || []).filter((a) => a.achieved);
    },
    crowns() {
      return (this.stats && this.stats.crowns) || [];
    },
    years() {
      return (this.stats && this.stats.years) || [];
    },
  },
  async mounted() {
    await this.fetchStats();
  },
  methods: {
    async fetchStats() {
      this.state = "loading";
      try {
        // 草(sanpaiHistoryGo)と同じく Hosting CDN 経由でエッジキャッシュさせる。
        const res = await this.$axios.get("/profileStatsGo", {
          baseURL: this.$config.rankingBaseUrl || this.$config.apiUrl,
          params: { user: this.screenName },
        });
        this.stats = res.data;
        this.state = "loaded";
      } catch (e) {
        this.state = "error";
      }
    },
  },
};
</script>

<style scoped>
/* ストリーク継続中の炎(元の🔥に合わせて琥珀で彩色) */
.streak-fire {
  color: var(--color-accent);
}

.profile-stats {
  background: var(--color-surface);
  border: 1px solid rgba(255, 255, 255, 0.08);
}
.stats-title {
  font-weight: 700;
}
.stats-sub {
  color: var(--color-text-muted);
  font-size: 0.85rem;
}

/* 数値タイル */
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
.tile-value.tile-date {
  font-size: 1.05rem;
  padding-top: 0.35rem;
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

/* 称号チップ */
.badges {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
/* 入賞称号は琥珀寄りにして通常の称号と区別する */
.crown-chip {
  border-color: rgba(255, 196, 120, 0.6);
  background: rgba(255, 196, 120, 0.12);
}
/* 2位は銀、3位は銅 */
.crown-chip.crown-place-2 {
  border-color: rgba(214, 222, 232, 0.6);
  background: rgba(214, 222, 232, 0.1);
}
.crown-chip.crown-place-3 {
  border-color: rgba(205, 140, 90, 0.6);
  background: rgba(205, 140, 90, 0.12);
}
/* ミニゲームの実績は朱寄り */
.minigame-chip {
  border-color: rgba(239, 106, 90, 0.55);
  background: rgba(239, 106, 90, 0.1);
}
.crown-count {
  font-weight: 700;
  color: var(--color-accent-soft);
}

.badge-chip {
  background: rgba(255, 196, 120, 0.12);
  border: 1px solid rgba(255, 196, 120, 0.4);
  border-radius: 999px;
  padding: 3px 10px;
  font-size: 0.85rem;
  white-space: nowrap;
}
.badge-chip.tier-chip {
  background: rgba(255, 255, 255, 0.06);
  border-color: rgba(255, 255, 255, 0.15);
}

/* 読み込み中の「...」 */
.dots::after {
  content: "";
  animation: stats-dots 1.2s steps(4, end) infinite;
}
@keyframes stats-dots {
  0% {
    content: "";
  }
  25% {
    content: "・";
  }
  50% {
    content: "・・";
  }
  75% {
    content: "・・・";
  }
  100% {
    content: "";
  }
}
</style>
