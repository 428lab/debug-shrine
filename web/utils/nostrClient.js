// Nostr への投稿(NIP-07 のブラウザ拡張、または NIP-46 のリモート署名)。
//
// - 連携はこの端末のブラウザの中(localStorage の STORE_KEY)にだけ保存する。サーバーには送らない。
//   外す(disconnect)までそのまま使える
//   - nip07: { method: "nip07", pubkey }
//   - nip46: { method: "nip46", pubkey, clientSecret(このサイト用に作った鍵。hex), bunker: { pubkey, relays } }
// - 投稿先のリレーは、その人のリレーリスト(NIP-65 の kind:10002 の書き込み用。無ければ kind:3 の
//   content)を、よく使われるリレー(BOOTSTRAP_RELAYS)から読んで使う。見つからない時だけ BOOTSTRAP_RELAYS
// - nostr-tools は投稿・連携の時だけ読む(ページを開いただけでは読まない)
//
// nostr-tools は package.json の exports を使うが、Nuxt 2 の webpack 4 は読めないので lib/esm を直接指す。

const STORE_KEY = "debug-shrine:nostr";
export const BOOTSTRAP_RELAYS = ["wss://relay.damus.io", "wss://nos.lol", "wss://relay.nostr.band", "wss://yabu.me", "wss://relay-jp.nostr.wirednet.jp"];
const RELAY_LIST_TIMEOUT = 4000;
const PUBLISH_TIMEOUT = 8000;
const MAX_WRITE_RELAYS = 8;
const CLIENT_META = { name: "でばっぐ神社", url: "https://debug-shrine.428lab.net" };

function lib() {
  return Promise.all([
    import("nostr-tools/lib/esm/pool.js"),
    import("nostr-tools/lib/esm/nip46.js"),
    import("nostr-tools/lib/esm/pure.js"),
    import("nostr-tools/lib/esm/nip19.js"),
    import("@noble/hashes/utils.js"),
  ]).then(([pool, nip46, pure, nip19, utils]) => ({ pool, nip46, pure, nip19, utils }));
}

export function loadConnection() {
  try {
    const v = JSON.parse(window.localStorage.getItem(STORE_KEY) || "null");
    const hex = (x) => typeof x === "string" && /^[0-9a-f]{64}$/.test(x);
    if (v && v.method === "nip07" && hex(v.pubkey)) return v;
    if (v && v.method === "nip46" && hex(v.pubkey) && hex(v.clientSecret) && v.bunker && hex(v.bunker.pubkey) && Array.isArray(v.bunker.relays)) return v;
  } catch (e) {
    // 読めなければ連携していないことにする
  }
  return null;
}

function saveConnection(c) {
  try {
    if (c) window.localStorage.setItem(STORE_KEY, JSON.stringify(c));
    else window.localStorage.removeItem(STORE_KEY);
  } catch (e) {
    // 保存できない環境(プライベートモードなど)では、このページにいる間だけ使える
  }
  memory = c;
  listeners.forEach((f) => f(c));
}

let memory;
const listeners = new Set();
// 連携が変わった時に呼ぶ(同じページの別のボタン・設定欄をそろえる)
export function onConnectionChange(f) {
  listeners.add(f);
  return () => listeners.delete(f);
}
export function currentConnection() {
  if (memory === undefined) memory = loadConnection();
  return memory;
}

export function hasNip07() {
  return typeof window !== "undefined" && !!window.nostr && typeof window.nostr.signEvent === "function";
}

export async function npubOf(pubkey) {
  const { nip19 } = await lib();
  return nip19.npubEncode(pubkey);
}

// ---- 連携 ----
export async function connectNip07() {
  if (!hasNip07()) throw new Error("Nostr のブラウザ拡張(NIP-07)が見つかりません");
  const pubkey = await window.nostr.getPublicKey();
  if (!/^[0-9a-f]{64}$/.test(pubkey || "")) throw new Error("公開鍵を受け取れませんでした");
  saveConnection({ method: "nip07", pubkey });
  return pubkey;
}

// NIP-46 の接続(開いている間は使い回す)。gen は接続をやり直すたびに増やし、古い待ちが後から
// 終わっても上書きしないようにする
let bunkerSigner = null;
let bunkerPool = null;
let signerPromise = null;
let gen = 0;
// 署名する側で承認が要る時の知らせ先。今それを待っている画面(連携の欄・投稿ボタン)が入れる
let authHandler = null;
const onauth = (url) => {
  if (authHandler) authHandler(url);
};
export function setAuthHandler(f) {
  authHandler = f;
}

async function finishNip46(L, sk, signer, pool, myGen) {
  try {
    const pubkey = await signer.getPublicKey();
    if (myGen !== gen) throw new Error("cancelled");
    bunkerSigner = signer;
    bunkerPool = pool;
    signerPromise = Promise.resolve(signer);
    saveConnection({
      method: "nip46",
      pubkey,
      clientSecret: L.utils.bytesToHex(sk),
      bunker: { pubkey: signer.bp.pubkey, relays: signer.bp.relays },
    });
    return pubkey;
  } catch (e) {
    closeQuietly(signer, pool);
    throw e;
  }
}

function closeQuietly(signer, pool) {
  try {
    if (signer) signer.close().catch(() => {});
  } catch (e) {
    // 閉じるだけ
  }
  if (pool) pool.destroy();
}

// bunker://… または NIP-05(name@example.com)で、署名する側に接続する
export async function connectBunker(input) {
  const L = await lib();
  const bp = await L.nip46.parseBunkerInput((input || "").trim());
  if (!bp) throw new Error("bunker:// の URL か NIP-05 を入れてください");
  closeBunker();
  const myGen = gen;
  const sk = L.pure.generateSecretKey();
  const pool = new L.pool.SimplePool();
  const signer = L.nip46.BunkerSigner.fromBunker(sk, bp, { pool, onauth });
  try {
    await signer.connect(CLIENT_META);
  } catch (e) {
    closeQuietly(signer, pool);
    throw e;
  }
  return finishNip46(L, sk, signer, pool, myGen);
}

// nostrconnect:// の URI を作り、署名アプリで読み取られるのを待つ。
// 戻り値の uri を見せ、wait() で接続が済むのを待つ(NC_WAIT_MS で諦める)。cancel() でやめる
const NC_WAIT_MS = 5 * 60 * 1000;
export async function startNostrConnect() {
  const L = await lib();
  closeBunker();
  const myGen = gen;
  const sk = L.pure.generateSecretKey();
  const secret = L.utils.bytesToHex(L.pure.generateSecretKey()).slice(0, 16);
  const relays = ["wss://relay.nsec.app", "wss://nos.lol"];
  const uri = L.nip46.createNostrConnectURI(Object.assign({ clientPubkey: L.pure.getPublicKey(sk), relays, secret, perms: ["sign_event:1", "get_public_key"] }, CLIENT_META));
  const ac = new AbortController();
  const timer = setTimeout(() => ac.abort(), NC_WAIT_MS);
  const pool = new L.pool.SimplePool();
  return {
    uri,
    wait: async () => {
      let signer;
      try {
        signer = await L.nip46.BunkerSigner.fromURI(sk, uri, { pool, onauth }, ac.signal);
      } catch (e) {
        pool.destroy();
        throw new Error(ac.signal.aborted ? "署名アプリからの接続がありませんでした" : (e && e.message) || "接続できませんでした");
      } finally {
        clearTimeout(timer);
      }
      return finishNip46(L, sk, signer, pool, myGen);
    },
    cancel: () => ac.abort(),
  };
}

function closeBunker() {
  gen++;
  closeQuietly(bunkerSigner, bunkerPool);
  bunkerSigner = null;
  bunkerPool = null;
  signerPromise = null;
}

export async function disconnect() {
  closeBunker();
  saveConnection(null);
}

async function getSigner(conn) {
  if (conn.method === "nip07") {
    if (!hasNip07()) throw new Error("Nostr のブラウザ拡張(NIP-07)が見つかりません。この端末では連携し直してください");
    const pk = await window.nostr.getPublicKey();
    if (pk !== conn.pubkey) throw new Error("ブラウザ拡張の鍵が、連携した時と違います。連携し直してください");
    return { signEvent: (e) => window.nostr.signEvent(e) };
  }
  // 読み込み直した後は、保存した鍵で bunker に話す(同時に呼ばれても 1 つだけ作る)
  if (!signerPromise) {
    signerPromise = lib().then((L) => {
      bunkerPool = new L.pool.SimplePool();
      bunkerSigner = L.nip46.BunkerSigner.fromBunker(L.utils.hexToBytes(conn.clientSecret), Object.assign({ secret: null }, conn.bunker), { pool: bunkerPool, onauth });
      return bunkerSigner;
    });
  }
  return signerPromise;
}

// ---- リレー ----
function normRelay(u) {
  try {
    const url = new URL(u);
    if (url.protocol !== "wss:" && url.protocol !== "ws:") return null;
    return url.toString().replace(/\/$/, "");
  } catch (e) {
    return null;
  }
}

// その人の書き込み用のリレー(kind:10002 の r タグで "read" でないもの。無ければ kind:3 の content)
export function writeRelaysFrom(events) {
  const newest = (kind) => events.filter((e) => e.kind === kind).sort((a, b) => b.created_at - a.created_at)[0];
  const out = [];
  const add = (u) => {
    const n = normRelay(u);
    if (n && !out.includes(n)) out.push(n);
  };
  const list = newest(10002);
  if (list) {
    for (const t of list.tags) if (t[0] === "r" && t[1] && t[2] !== "read") add(t[1]);
  }
  if (out.length === 0) {
    const contacts = newest(3);
    if (contacts && contacts.content) {
      try {
        const m = JSON.parse(contacts.content);
        for (const [u, o] of Object.entries(m || {})) if (!o || o.write !== false) add(u);
      } catch (e) {
        // 壊れた content は使わない
      }
    }
  }
  return out.slice(0, MAX_WRITE_RELAYS);
}

export async function fetchWriteRelays(pubkey, pool) {
  const events = await pool.querySync(BOOTSTRAP_RELAYS, { kinds: [10002, 3], authors: [pubkey] }, { maxWait: RELAY_LIST_TIMEOUT });
  return writeRelaysFrom(events);
}

// ---- 投稿 ----
// 承認の知らせは setAuthHandler で受ける。戻り値: { ok: 届いたリレーの数, relays: 送ったリレー, fallback: 自分のリレーが見つからなかった, id }
export async function postNote(content) {
  const conn = currentConnection();
  if (!conn) throw new Error("Nostr と連携していません");
  const L = await lib();
  const signer = await getSigner(conn);
  const pool = new L.pool.SimplePool();
  try {
    let relays = await fetchWriteRelays(conn.pubkey, pool);
    const fallback = relays.length === 0;
    if (fallback) relays = BOOTSTRAP_RELAYS;
    const tmpl = { kind: 1, created_at: Math.floor(Date.now() / 1000), tags: [["t", "でばっぐ神社"]], content };
    const ev = await signer.signEvent(tmpl);
    if (ev.pubkey !== conn.pubkey) throw new Error("署名した鍵が、連携した鍵と違います");
    const timers = [];
    const results = await Promise.allSettled(
      pool.publish(relays, ev).map((p) => Promise.race([p, new Promise((resolve, reject) => timers.push(setTimeout(() => reject(new Error("timeout")), PUBLISH_TIMEOUT)))]))
    );
    timers.forEach(clearTimeout);
    const ok = results.filter((r) => r.status === "fulfilled").length;
    if (ok === 0) throw new Error("どのリレーにも届きませんでした");
    return { ok, relays, fallback, id: ev.id };
  } finally {
    pool.destroy();
  }
}
