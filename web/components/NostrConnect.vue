<template>
  <!-- Nostr との連携(NIP-07 のブラウザ拡張 / NIP-46 のリモート署名)。連携はこの端末のブラウザにだけ保存する。
       compact: 投稿ボタンの下に出す時(見出しなし)。連携できたら connected を出す -->
  <div class="nostr-connect" :class="{ 'p-3 rounded card-box': !compact }">
    <h2 v-if="!compact" class="nc-title fs-6 mb-2"><i class="fas fa-fw fa-bolt"></i> Nostr 連携</h2>

    <template v-if="conn">
      <div class="d-flex align-items-center flex-wrap gap-2">
        <span class="nc-sub">{{ conn.method === "nip07" ? "ブラウザ拡張(NIP-07)" : "リモート署名(NIP-46)" }}で連携中</span>
        <code class="nc-npub">{{ npubShort }}</code>
        <button type="button" class="btn btn-sm btn-outline-light ms-auto" :disabled="busy" @click="unlink">連携を外す</button>
      </div>
      <p v-if="!compact" class="nc-sub mt-2 mb-0">
        参拝・おみくじ・ミニゲームの結果を「Nostr に投稿」ボタンから投稿できます。投稿先は、あなたのリレーリスト(NIP-65)のリレーです。
        連携はこのブラウザにだけ保存されます。
      </p>
    </template>

    <template v-else>
      <p class="nc-sub mb-2">
        Nostr に投稿するには連携してください。連携はこのブラウザにだけ保存され、外すまで使えます。
      </p>
      <div class="d-flex flex-wrap gap-2">
        <button v-if="nip07" type="button" class="btn btn-sm btn-light" :disabled="busy" @click="linkNip07">
          ブラウザ拡張(NIP-07)で連携
        </button>
        <button type="button" class="btn btn-sm btn-outline-light" :disabled="busy" @click="mode = mode === 'bunker' ? '' : 'bunker'">
          リモート署名(NIP-46)で連携
        </button>
      </div>
      <p v-if="!nip07" class="nc-sub mt-2 mb-0">このブラウザには Nostr の拡張(nos2x・Alby など)が見つかりません。</p>

      <div v-if="mode === 'bunker'" class="mt-3">
        <form class="d-flex gap-2" @submit.prevent="linkBunker">
          <input v-model.trim="bunkerInput" class="form-control form-control-sm" placeholder="bunker://… または name@example.com" autocomplete="off" autocapitalize="off" spellcheck="false" />
          <button type="submit" class="btn btn-sm btn-light text-nowrap" :disabled="busy || !bunkerInput">接続</button>
        </form>
        <div class="nc-sub mt-2">
          または署名アプリ(Amber・nsec.app など)で読み取る:
          <button type="button" class="btn btn-sm btn-link p-0 align-baseline" :disabled="busy" @click="makeConnectUri">nostrconnect:// を作る</button>
        </div>
        <div v-if="connectUri" class="mt-2">
          <textarea class="form-control form-control-sm nc-uri" rows="3" readonly :value="connectUri" @focus="$event.target.select()"></textarea>
          <div class="d-flex gap-2 mt-1 align-items-center">
            <a :href="connectUri" class="btn btn-sm btn-outline-light">アプリで開く</a>
            <button type="button" class="btn btn-sm btn-outline-light" @click="copyUri">{{ copied ? "コピーしました" : "コピー" }}</button>
            <span class="nc-sub">署名アプリで承認されるのを待っています<span class="dots"></span></span>
            <button type="button" class="btn btn-sm btn-link p-0" @click="cancelConnect">やめる</button>
          </div>
        </div>
      </div>
      <p v-if="authUrl" class="nc-sub mt-2 mb-0">
        署名する側で承認が必要です: <a :href="authUrl" target="_blank" rel="noopener">承認のページを開く</a>
      </p>
    </template>
    <p v-if="error" class="notice-danger mt-2 mb-0"><i class="fas fa-fw fa-exclamation-triangle"></i> {{ error }}</p>
  </div>
</template>

<script>
// 連携の処理は nostrClient.js。ここは画面だけ。
import { currentConnection, onConnectionChange, hasNip07, connectNip07, connectBunker, startNostrConnect, disconnect, npubOf, setAuthHandler } from "@/utils/nostrClient";

export default {
  props: {
    compact: { type: Boolean, default: false },
  },
  data() {
    return { conn: null, npub: "", nip07: false, mode: "", bunkerInput: "", connectUri: "", copied: false, busy: false, error: "", authUrl: "" };
  },
  computed: {
    npubShort() {
      return this.npub ? this.npub.slice(0, 12) + "…" + this.npub.slice(-6) : "";
    },
  },
  watch: {
    conn: {
      async handler(c) {
        const npub = c ? await npubOf(c.pubkey) : "";
        if (c === this.conn) this.npub = npub; // 古い結果で上書きしない
      },
    },
  },
  mounted() {
    this.conn = currentConnection();
    // 拡張は読み込みが遅れることがあるので、少し後にも見る
    this.nip07 = hasNip07();
    this._t = setTimeout(() => (this.nip07 = hasNip07()), 800);
    this._off = onConnectionChange((c) => (this.conn = c));
  },
  beforeDestroy() {
    clearTimeout(this._t);
    if (this._off) this._off();
    if (this._nc) this._nc.cancel();
    setAuthHandler(null);
  },
  methods: {
    onauth(url) {
      this.authUrl = url;
    },
    async run(fn) {
      setAuthHandler(this.onauth);
      this.busy = true;
      this.error = "";
      try {
        await fn();
        this.mode = "";
        this.connectUri = "";
        this.authUrl = "";
        this.$emit("connected");
      } catch (e) {
        this.error = (e && e.message) || "連携できませんでした";
      } finally {
        this.busy = false;
      }
    },
    linkNip07() {
      return this.run(() => connectNip07());
    },
    linkBunker() {
      return this.run(() => connectBunker(this.bunkerInput));
    },
    async makeConnectUri() {
      this.error = "";
      if (this._nc) this._nc.cancel();
      try {
        const nc = await startNostrConnect();
        this._nc = nc;
        this.connectUri = nc.uri;
        await this.run(() => nc.wait());
      } catch (e) {
        this.error = (e && e.message) || "接続できませんでした";
      }
    },
    cancelConnect() {
      if (this._nc) this._nc.cancel();
    },
    async copyUri() {
      try {
        await navigator.clipboard.writeText(this.connectUri);
        this.copied = true;
        setTimeout(() => (this.copied = false), 2000);
      } catch (e) {
        // コピーできなければ、欄を選んで手でコピーしてもらう
      }
    },
    async unlink() {
      this.busy = true;
      try {
        await disconnect();
      } finally {
        this.busy = false;
      }
    },
  },
};
</script>

<style scoped>
.card-box {
  background: var(--color-surface);
  border: 1px solid rgba(255, 255, 255, 0.08);
}
.nc-title {
  font-weight: 700;
}
.nc-sub {
  color: var(--color-text-muted);
  font-size: 0.85rem;
}
.nc-npub {
  color: #c9a7ff;
}
.nc-uri {
  font-size: 0.75rem;
  word-break: break-all;
}
.dots::after {
  content: "";
  animation: nc-dots 1.2s steps(4) infinite;
}
@keyframes nc-dots {
  0% {
    content: "";
  }
  25% {
    content: ".";
  }
  50% {
    content: "..";
  }
  75% {
    content: "...";
  }
}
</style>
