<template>
  <div class="container py-3">
    <div class="mb-2"><nuxt-link to="/games">&lt; ミニゲーム一覧</nuxt-link></div>
    <h1 class="h4 text-center mb-3">サイバー弾き盤 <small class="fs-6 kana">さいばーはじきばん</small></h1>

    <div class="pb-card mx-auto p-3 rounded text-center">
      <template v-if="result">
        <div class="pb-label">SCORE</div>
        <div class="pb-result">{{ result.score.toLocaleString() }}</div>
        <div class="pb-best" :class="{ hot: result.newBest }">
          {{ result.newBest ? "ベスト更新!" : `ベスト ${best.toLocaleString()}` }}
        </div>
        <MinigameRankLine class="mt-2" :state="mgSend" :ranks="mgRanks" :to="rankTo" :share-text="shareText" />
      </template>
      <template v-else>
        <p class="mb-2">
          玉は 3 個。右の玉を<b>下に引いて放つ</b>と発射、画面の<b>左右をタップ</b>でフリッパー。
          バンパー・ランプ・ワープ・ドロップターゲットで点を稼ぎ、B・U・G のレーンを全部点けると倍率が上がる(最大 ×5)。
        </p>
        <p class="pb-sub mb-0">キーボード: ← → (Z / M)でフリッパー、スペースで発射</p>
        <div v-if="best > 0" class="pb-best mt-2">ベスト {{ best.toLocaleString() }}</div>
      </template>
      <button type="button" class="btn btn-light mt-3 px-4" @click="start">{{ result ? "もう一度" : "はじめる" }}</button>
      <div v-if="!result" class="mt-2">
        <nuxt-link :to="rankTo" class="pb-sub"><i class="fas fa-fw fa-crown"></i> ランキング</nuxt-link>
      </div>
    </div>

    <OmikujiPinball v-if="playing" :key="runKey" arcade @score="onScore" @over="onOver" @quit="quit">
      <MinigameToasts :toasts="mgToasts" />
    </OmikujiPinball>
  </div>
</template>

<script>
import OmikujiPinball from "@/components/OmikujiPinball.vue";
import MinigameOnline, { rankingLink } from "@/components/minigameOnline";
import MinigameToasts from "@/components/MinigameToasts.vue";
import MinigameRankLine from "@/components/MinigameRankLine.vue";

// ミニゲーム「サイバー弾き盤」。おみくじの演出の盤面(omikujiPinball.js の mode: "game")で、
// 玉 3 個の点数を競う。ハイスコアはこの端末に保存し、ログインしていればランキングにも送る。
const BEST_KEY = "debug-shrine:pinball:best";
const OVER_MS = 1600; // 玉が尽きてから結果へ

function loadBest() {
  try {
    return Number(window.localStorage.getItem(BEST_KEY)) || 0;
  } catch (e) {
    return 0;
  }
}
function saveBest(v) {
  try {
    window.localStorage.setItem(BEST_KEY, String(v));
  } catch (e) {
    // 保存できなくても遊べる
  }
}

export default {
  components: { OmikujiPinball, MinigameToasts, MinigameRankLine },
  mixins: [MinigameOnline],
  data() {
    return { playing: false, runKey: 0, best: 0, result: null };
  },
  head() {
    return { title: "サイバー弾き盤 | でばっぐ神社" };
  },
  computed: {
    rankTo() {
      return rankingLink("pinball");
    },
    shareText() {
      if (!this.result) return "";
      return `サイバー弾き盤で ${this.result.score.toLocaleString()} 点!\n#でばっぐ神社\n${(this.$config.baseUrl || "").replace(/\/$/, "")}/games/pinball`;
    },
  },
  mounted() {
    this.best = loadBest();
  },
  beforeDestroy() {
    clearTimeout(this._overTimer);
  },
  methods: {
    start() {
      clearTimeout(this._overTimer);
      this.mgReset();
      this.result = null;
      this.runKey++;
      this.playing = true;
    },
    onScore(score) {
      this.mgLive("pinball", { "pinball.score": score });
    },
    onOver(r) {
      const newBest = r.score > this.best;
      if (newBest) {
        this.best = r.score;
        saveBest(r.score);
      }
      this.mgSubmit({ game: "pinball", score: r.score, duration_ms: r.durationMs });
      this._overTimer = setTimeout(() => {
        this.playing = false;
        this.result = { score: r.score, newBest };
      }, OVER_MS);
    },
    quit() {
      clearTimeout(this._overTimer);
      this.playing = false;
    },
  },
};
</script>

<style scoped>
.kana {
  opacity: 0.75;
}
.pb-card {
  max-width: 460px;
  background: var(--color-surface);
  border: 1px solid rgba(56, 232, 255, 0.35);
}
.pb-sub {
  color: var(--color-text-muted);
  font-size: 0.85rem;
}
.pb-label {
  letter-spacing: 0.3em;
  color: #7ff1ff;
  font-size: 0.85rem;
}
.pb-result {
  font-size: 2.6rem;
  font-weight: 900;
  line-height: 1.1;
}
.pb-best {
  color: var(--color-text-muted);
}
.pb-best.hot {
  color: #ffc45a;
  font-weight: 700;
}
</style>
