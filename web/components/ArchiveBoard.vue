<template>
  <div class="card card-shrine ranking-card">
    <div class="card-header ranking-header">
      {{ title }}
      <div class="ranking-note">{{ note }}</div>
    </div>
    <div class="list-group list-group-flush">
      <nuxt-link
        class="list-group-item list-group-item-action d-flex align-items-center"
        v-for="item in shownEntries"
        :key="item.screen_name"
        :to="`/u/` + item.screen_name"
      >
        <div class="me-3">{{ item.rank }} 位</div>
        <div class="me-2">
          <img :src="item.image_path" class="rounded-icon" height="30px" alt="" />
        </div>
        <div class="flex-fill me-2">{{ item.display_name }}</div>
        <div class="me-2">{{ item.value }} {{ unit }}</div>
        <div><i class="fas fa-fw fa-chevron-right"></i></div>
      </nuxt-link>
      <div v-if="entries.length === 0" class="list-group-item ranking-empty">
        この期間は記録がありませんでした。
      </div>
      <button
        v-if="entries.length > collapsedCount"
        type="button"
        class="list-group-item list-group-item-action ranking-more"
        @click="expanded = !expanded"
      >
        <template v-if="expanded">
          <i class="fas fa-fw fa-chevron-up"></i> 上位{{ collapsedCount }}位までに戻す
        </template>
        <template v-else>
          <i class="fas fa-fw fa-chevron-down"></i> {{ lastRank }}位まで表示
        </template>
      </button>
    </div>
  </div>
</template>

<script>
// 締め済みランキングの表示(過去ランキングページ用)。
// 現在のランキング(Ranking.vue)と違い、切替もフォールバックも無い確定表示。
export default {
  props: {
    title: { type: String, required: true },
    note: { type: String, default: "" },
    unit: { type: String, required: true },
    entries: { type: Array, default: () => [] },
    // これより多いとき(年間は上位100件)は畳んで出し、押すと全部見せる。
    collapsedCount: { type: Number, default: 10 },
  },
  data() {
    return { expanded: false };
  },
  computed: {
    // 同点があると件数と最後の順位は一致しないので、順位のほうを見せる。
    lastRank() {
      const last = this.entries[this.entries.length - 1];
      return last ? last.rank : 0;
    },
    shownEntries() {
      return this.expanded ? this.entries : this.entries.slice(0, this.collapsedCount);
    },
  },
  watch: {
    // 別の期間に切り替えたら畳み直す。
    entries() {
      this.expanded = false;
    },
  },
};
</script>

<style scoped>
.ranking-header {
  background-color: rgba(255, 255, 255, 0.04);
  color: var(--color-text);
  font-weight: 700;
  border-bottom: 1px solid var(--color-surface-border);
}
.ranking-note {
  color: var(--color-text-muted, #9a9a9a);
  font-size: 0.78rem;
  font-weight: 400;
}
.ranking-card .list-group-item {
  background-color: transparent;
  color: var(--color-text);
  border-color: var(--color-surface-border);
}
.ranking-card .list-group-item-action:hover,
.ranking-card .list-group-item-action:focus {
  background-color: rgba(255, 255, 255, 0.06);
  color: var(--color-text);
}
.ranking-empty {
  color: var(--color-text-muted, #9a9a9a);
  font-size: 0.9rem;
}
.ranking-more {
  color: var(--color-text-muted, #9a9a9a);
  font-size: 0.9rem;
  text-align: center;
}
</style>
