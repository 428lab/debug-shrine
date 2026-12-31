<template>
  <!-- 「Nostr に投稿」ボタン。連携していなければ、押した時にその場で連携の欄を出し、連携できたら投稿する -->
  <div class="nostr-post">
    <button type="button" class="btn btn-nostr" :class="small ? 'btn-sm' : ''" :disabled="state === 'posting' || state === 'done' || !text" @click="onClick">
      <i class="fas fa-fw fa-bolt"></i>
      {{ state === "posting" ? "投稿しています…" : state === "done" ? "投稿しました" : "Nostr に投稿" }}
    </button>
    <div v-if="state === 'done'" class="np-note">{{ doneText }}</div>
    <div v-if="state === 'error'" class="np-note np-error">{{ error }}</div>
    <div v-if="authUrl" class="np-note">署名する側で承認が必要です: <a :href="authUrl" target="_blank" rel="noopener">承認のページを開く</a></div>
    <NostrConnect v-if="needConnect" compact class="mt-2 text-start" @connected="onConnected" />
  </div>
</template>

<script>
import { currentConnection, postNote, setAuthHandler } from "@/utils/nostrClient";
import NostrConnect from "@/components/NostrConnect.vue";

export default {
  components: { NostrConnect },
  props: {
    text: { type: String, default: "" },
    small: { type: Boolean, default: false },
  },
  data() {
    return { state: "idle", needConnect: false, result: null, error: "", authUrl: "" };
  },
  computed: {
    doneText() {
      const r = this.result;
      if (!r) return "";
      return r.fallback ? `あなたのリレーリストが見つからなかったので、よく使われるリレー ${r.ok} か所に投稿しました` : `あなたのリレー ${r.ok} か所に投稿しました`;
    },
  },
  watch: {
    // 文面が変わったら、また投稿できるように
    text() {
      if (this.state === "done") this.state = "idle";
    },
  },
  methods: {
    onClick() {
      if (!currentConnection()) {
        this.needConnect = true;
        return;
      }
      this.post();
    },
    onConnected() {
      this.needConnect = false;
      this.post();
    },
    async post() {
      this.state = "posting";
      this.error = "";
      try {
        setAuthHandler((url) => (this.authUrl = url));
        this.result = await postNote(this.text);
        this.state = "done";
      } catch (e) {
        this.error = (e && e.message) || "投稿できませんでした";
        this.state = "error";
      } finally {
        this.authUrl = "";
      }
    },
  },
};
</script>

<style scoped>
.btn-nostr {
  background: #8e30eb;
  color: #fff;
  border: none;
}
.btn-nostr:hover,
.btn-nostr:focus {
  background: #7a22d4;
  color: #fff;
}
.np-note {
  color: var(--color-text-muted);
  font-size: 0.8rem;
  margin-top: 4px;
}
.np-error {
  color: #ff8a8a;
}
</style>
