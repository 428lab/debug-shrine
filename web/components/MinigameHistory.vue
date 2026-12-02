<template>
  <!-- ミニゲームの週ごとのベストと順位(直近 12 週)。遊んだ週が無ければ何も出さない -->
  <div v-if="state === 'loaded' && boards.length > 0" class="mg-history p-3 rounded">
    <div class="d-flex justify-content-between align-items-center flex-wrap gap-2 mb-2">
      <h2 class="mgh-title fs-6 mb-0"><i class="fas fa-fw fa-gamepad"></i> ミニゲームの記録(週ごと)</h2>
      <select v-model="selected" class="form-select form-select-sm mgh-select" aria-label="ゲーム">
        <option v-for="b in boards" :key="b.board" :value="b.board">{{ boardLabel(b.board) }}</option>
      </select>
    </div>

    <div class="mgh-sub mb-1">週のベスト</div>
    <svg class="mgh-chart" :viewBox="`0 0 ${W} ${H}`" role="img" :aria-label="boardLabel(selected) + ' の週ごとのベスト'">
      <line v-for="g in scoreGrid" :key="'sg' + g.y" :x1="PL" :x2="W - PR" :y1="g.y" :y2="g.y" class="grid" />
      <text v-for="g in scoreGrid" :key="'st' + g.y" :x="PL - 6" :y="g.y + 4" class="axis" text-anchor="end">{{ g.label }}</text>
      <polyline :points="scoreLine" class="line score" />
      <g v-for="p in points" :key="'s' + p.week">
        <circle :cx="p.x" :cy="p.sy" :r="p.best ? 5 : 3.5" class="dot score" :class="{ best: p.best }">
          <title>{{ weekText(p.week) }}の週: {{ p.score.toLocaleString() }} 点</title>
        </circle>
      </g>
      <text v-for="t in xTicks" :key="'x' + t.week" :x="t.x" :y="H - 4" class="axis" :text-anchor="t.anchor">{{ t.label }}</text>
    </svg>

    <div class="mgh-sub mt-2 mb-1">週間ランキングの順位</div>
    <svg class="mgh-chart" :viewBox="`0 0 ${W} ${H}`" role="img" :aria-label="boardLabel(selected) + ' の週ごとの順位'">
      <line v-for="g in rankGrid" :key="'rg' + g.y" :x1="PL" :x2="W - PR" :y1="g.y" :y2="g.y" class="grid" />
      <text v-for="g in rankGrid" :key="'rt' + g.y" :x="PL - 6" :y="g.y + 4" class="axis" text-anchor="end">{{ g.label }}</text>
      <polyline :points="rankLine" class="line rank" />
      <g v-for="p in points" :key="'r' + p.week">
        <circle :cx="p.x" :cy="p.ry" r="3.5" class="dot rank" :class="'place-' + Math.min(p.rank, 4)">
          <title>{{ weekText(p.week) }}の週: {{ p.rank }} 位 / {{ p.entrants }} 人</title>
        </circle>
        <text :x="p.x" :y="p.ry - 8" class="rank-label" text-anchor="middle">{{ p.rank }}位</text>
      </g>
      <text v-for="t in xTicks" :key="'xr' + t.week" :x="t.x" :y="H - 4" class="axis" :text-anchor="t.anchor">{{ t.label }}</text>
    </svg>
    <div class="mgh-sub mt-1 text-end">
      <nuxt-link :to="rankingLink" class="mgh-link">ランキングを見る</nuxt-link>
    </div>
  </div>
</template>

<script>
// データ源は minigameGo?history=1&user={screen_name}(週間ランキングに残っている各週のベストと、
// その週の順位・人数)。グラフは SVG で描く。
const GAMES = { ostrich: "韋駝天", typo: "誤字祓い", pinball: "サイバー弾き盤" };
// rhythmSongs.js・rhythmChart.js の LEVELS と同じ名前(曲の合成コードまで読み込まないよう、名前だけ持つ)
const SONGS = { kagura: "御神楽", shippu: "疾風迅雷", matsuri: "祭ノ宵", ten: "天ノ調" };
const LEVELS = { easy: "参拝", normal: "祈願", hard: "修行" };

// 横幅は表示している幅に合わせる(縮めると文字が小さくなりすぎるので)
const H = 150;
const PL = 52; // 左の余白(目盛り)
const PR = 16;
const PT = 18;
const PB = 22;

function niceMax(v) {
  if (v <= 0) return 1;
  const p = Math.pow(10, Math.floor(Math.log10(v)));
  for (const m of [1, 2, 2.5, 5, 10]) if (m * p >= v) return m * p;
  return 10 * p;
}

function shortNum(n) {
  if (n >= 1e6) return n / 1e6 + "M";
  if (n >= 1e4) return n / 1e3 + "k";
  return String(n);
}

export default {
  props: {
    screenName: { type: String, required: true },
  },
  data() {
    return { state: "loading", boards: [], weeks: [], selected: "", W: 640, H, PL, PR };
  },
  computed: {
    current() {
      return this.boards.find((b) => b.board === this.selected) || { weeks: [] };
    },
    xOf() {
      const n = Math.max(this.weeks.length - 1, 1);
      return (week) => PL + ((this.W - PL - PR) * this.weeks.indexOf(week)) / n;
    },
    scoreMax() {
      return niceMax(Math.max(...this.current.weeks.map((w) => w.score), 1));
    },
    rankMax() {
      return Math.max(...this.current.weeks.map((w) => w.rank), 3);
    },
    points() {
      let best = -1;
      return this.current.weeks.map((w) => {
        const isBest = w.score > best;
        if (isBest) best = w.score;
        return {
          ...w,
          best: isBest,
          x: this.xOf(w.week),
          sy: PT + (H - PT - PB) * (1 - w.score / this.scoreMax),
          // 1 位が一番上
          ry: PT + ((H - PT - PB) * (w.rank - 1)) / Math.max(this.rankMax - 1, 1),
        };
      });
    },
    scoreLine() {
      return this.points.map((p) => `${p.x},${p.sy}`).join(" ");
    },
    rankLine() {
      return this.points.map((p) => `${p.x},${p.ry}`).join(" ");
    },
    scoreGrid() {
      return [0, 0.5, 1].map((f) => ({ y: PT + (H - PT - PB) * (1 - f), label: shortNum(this.scoreMax * f) }));
    },
    rankGrid() {
      const max = this.rankMax;
      const ranks = [...new Set([1, Math.round((1 + max) / 2), max])];
      return ranks.map((r) => ({ y: PT + ((H - PT - PB) * (r - 1)) / Math.max(max - 1, 1), label: r + "位" }));
    },
    xTicks() {
      // 重ならないよう 1 目盛りに 56px 以上あける(最後の週=今週は必ず出す)
      const last = this.weeks.length - 1;
      const step = Math.max(1, Math.ceil((56 * last) / Math.max(this.W - PL - PR, 1)));
      return this.weeks
        .map((week, i) => ({ week, i }))
        .filter(({ i }) => (last - i) % step === 0)
        .map(({ week, i }) => ({ week, x: this.xOf(week), label: this.weekText(week), anchor: i === last ? "end" : "middle" }));
    },
    rankingLink() {
      const b = this.selected;
      if (b.startsWith("rhythm-")) {
        const [, song, level] = b.split("-");
        return `/games/ranking?game=rhythm&song=${song}&level=${level}&period=week`;
      }
      return `/games/ranking?game=${b}&period=week`;
    },
  },
  async mounted() {
    window.addEventListener("resize", this.measure);
    try {
      const res = await this.$axios.get("minigameGo", { params: { history: 1, user: this.screenName } });
      this.boards = (res.data && res.data.boards) || [];
      this.weeks = (res.data && res.data.weeks) || [];
      // 最初は一番多くの週で遊んだもの
      const top = this.boards.slice().sort((a, b) => b.weeks.length - a.weeks.length)[0];
      this.selected = top ? top.board : "";
      this.state = "loaded";
      this.$nextTick(this.measure);
    } catch (e) {
      // 補助の表示なので、読めなければ出さない
      this.state = "error";
    }
  },
  beforeDestroy() {
    window.removeEventListener("resize", this.measure);
  },
  methods: {
    measure() {
      const svg = this.$el && this.$el.querySelector && this.$el.querySelector(".mgh-chart");
      if (svg && svg.clientWidth > 0) this.W = Math.max(280, Math.round(svg.clientWidth));
    },
    boardLabel(board) {
      if (GAMES[board]) return GAMES[board];
      const [, song, level] = board.split("-");
      return `神楽ビート ${SONGS[song] || song}(${LEVELS[level] || level})`;
    },
    weekText(week) {
      const [, m, d] = week.split("-");
      return `${Number(m)}/${Number(d)}`;
    },
  },
};
</script>

<style scoped>
.mg-history {
  background: var(--color-surface);
  border: 1px solid rgba(255, 255, 255, 0.08);
}
.mgh-title {
  font-weight: 700;
}
.mgh-sub {
  color: var(--color-text-muted);
  font-size: 0.85rem;
}
.mgh-select {
  width: auto;
  max-width: 100%;
}
.mgh-link {
  color: inherit;
  text-decoration: underline;
}
.mgh-chart {
  width: 100%;
  height: auto;
  display: block;
}
.grid {
  stroke: rgba(255, 255, 255, 0.1);
}
.axis {
  fill: var(--color-text-muted);
  font-size: 11px;
}
.line {
  fill: none;
  stroke-width: 2;
}
.line.score {
  stroke: #ffb74d;
}
.line.rank {
  stroke: #64b5f6;
}
.dot.score {
  fill: #ffb74d;
}
.dot.score.best {
  fill: #ffe082;
  stroke: #fff;
  stroke-width: 1.5;
}
.dot.rank {
  fill: #64b5f6;
}
.dot.place-1 {
  fill: #ffd54f;
}
.dot.place-2 {
  fill: #cfd8dc;
}
.dot.place-3 {
  fill: #d7a26a;
}
.rank-label {
  fill: var(--color-text);
  font-size: 10px;
}
</style>
