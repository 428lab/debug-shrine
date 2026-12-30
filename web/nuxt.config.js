export default {
  // Disable server-side rendering (https://go.nuxtjs.dev/ssr-mode)
  ssr: false,

  // Target (https://go.nuxtjs.dev/config-target)
  target: 'static',

  publicRuntimeConfig: {
    baseUrl: process.env.BASE_URL || 'http://localhost:3000',
    apiUrl: process.env.API_URL,
    // ランキング取得をエッジキャッシュ(Firebase Hosting CDN)経由にするための
    // 取得先ベースURL。RANKING_BASE_URL に Hosting のオリジン(例: 本番の
    // https://d-shrine.jp)を設定すると、ランキング取得だけがそのオリジン経由
    // (firebase.json の /rankingGo rewrite → rankingGo 関数)になり、CDN が
    // Cache-Control に従ってエッジでキャッシュする。未設定時は apiUrl に
    // フォールバックし従来どおり関数を直叩きする(dev/emulator を壊さない)。
    rankingBaseUrl: process.env.RANKING_BASE_URL || process.env.API_URL,
    appEnv: process.env.APP_ENV,
    authEmulatorUrl: process.env.FIREBASE_AUTH_EMULATOR_URL
  },

  // Global page headers (https://go.nuxtjs.dev/config-head)
  head: {
    htmlAttrs: {
      lang: 'ja'
    },
    title: 'でばっぐ神社',
    meta: [
      { charset: 'utf-8' },
      { name: 'viewport', content: 'width=device-width, initial-scale=1' },
      { hid: 'og:title', name: 'og:title', content:'でばっぐ神社' },
      { hid: 'og:site_name', name: 'og:site_name', content:'でばっぐ神社' },
      { hid: 'apple-mobile-web-app-title', name: 'apple-mobile-web-app-title', content:'でばっぐ神社' },
      { hid: 'og:url', name: 'og:url', content: process.env.BASE_URL|| 'http://localhost:3000' },
      { hid: 'keywords', name: 'keywords', content: 'でばっぐ神社,デバッグ神社' },
      { hid: 'description', name: 'description', content: 'バグった時の神頼み。' },
      { hid: 'og:description', name: 'og:description', content: 'バグった時の神頼み。' },
      { hid: 'og:image', property: 'og:image', content: process.env.BASE_URL+`ogimage.png`},

      { hid: 'twitter:card', property: 'twitter:card', content: 'summary_large_image'},
      { hid: 'twitter:image', property: 'twitter:image', content: process.env.BASE_URL+`ogimage.png`},
      { hid: 'twitter:site', property:'twitter:site', content: 'debug_shrine' },
      { hid: 'twitter:title', property:'twitter:title', content: 'でばっぐ神社' },
      // { hid: 'twitter:url', property:'twitter:url',content: process.env.BASE_URL|| 'http://localhost:3000' },
      { hid: 'twitter:description', property:'twitter:description', content: 'バグった時の神頼み。' },

    ],
    link: [
      { rel: 'icon', type: 'image/x-icon', href: '/favicon.ico' },
      // 和文 Web フォント(font.css 参照)。JS に同梱すると初回ロードが重くなるため Google Fonts から配信
      { rel: 'preconnect', href: 'https://fonts.googleapis.com' },
      { rel: 'preconnect', href: 'https://fonts.gstatic.com', crossorigin: '' },
      { rel: 'stylesheet', href: 'https://fonts.googleapis.com/css2?family=Zen+Kaku+Gothic+New:wght@400;500;700&display=swap' }
    ],
    script: [
      { src: "/js/bootstrap.bundle.min.js" },
      // { type: "text/javascript", src: "~/assets/js/matter.js" },
      { src: "https://kit.fontawesome.com/18956ba71f.js", crossorigin:"anonymous"},
    ],
  },

  // Global CSS (https://go.nuxtjs.dev/config-css)
  css: [
    '~/assets/css/bootstrap.min.css',
    // 和文 Web フォントの指定(配信は head.link の Google Fonts)
    '~/assets/css/font.css',
    '~/assets/css/color.css',
    '~/assets/css/common.css',
  ],

  // Plugins to run before rendering page (https://go.nuxtjs.dev/config-plugins)
  plugins: [
    '~/plugins/persistedstate.js',
    '~/plugins/sw-update.client.js',
    '~/plugins/pwa-start.client.js',
  ],

  // Auto import components (https://go.nuxtjs.dev/config-components)
  components: true,

  // Modules for dev and build (recommended) (https://go.nuxtjs.dev/config-modules)
  buildModules: [
  ],

  // Modules (https://go.nuxtjs.dev/config-modules)
  modules: [
    '@nuxtjs/axios',
    '@nuxtjs/pwa',
    '@nuxtjs/firebase',
    '@nuxtjs/markdownit',
    ['@nuxtjs/google-gtag', {
      id: process.env.GTM_ID ? process.env.GTM_ID : 'G-xxxxxxxx',
      debug: false,
    }]
  ],

  firebase:
  {
    config: {
      apiKey: process.env.API_KEY,
      authDomain: process.env.AUTH_DOMAIN,
      databaseURL: process.env.DATABASE_URL,
      projectId: process.env.PROJECT_ID,
      storageBucket: process.env.STORAGE_BUCKET,
      messagingSenderId: process.env.MESSAGING_SENDER_ID,
      appId: process.env.APP_ID
    },
    services: {
      auth: process.env.APP_ENV!=='local' ? true :
      {
        persistence: 'local', // default
        ssr: false, // default
        // ホスト側の9099が他プロジェクトに使われている場合に上書きできるようにする
        emulatorPort: process.env.FIREBASE_AUTH_EMULATOR_PORT
          ? parseInt(process.env.FIREBASE_AUTH_EMULATOR_PORT, 10)
          : 9099,
        emulatorHost: 'http://localhost',
      }
    }
  },

  // Axios module configuration (https://go.nuxtjs.dev/config-axios)
  axios: {
    baseURL: process.env.API_URL
  },

  // pwa module configuration
  pwa: {
    // 新SWを待たせず即時有効化し、開いているクライアントの制御を奪う。
    // (プラグイン sw-update.client.js がこの切替を検知して自動リロードする)
    workbox: {
      skipWaiting: true,
      clientsClaim: true,
      cleanupOutdatedCaches: true,
    },
    manifest: {
      name: "でばっぐ神社",
      title: "でばっぐ神社",
      'og:title': 'でばっぐ神社',
      description: 'バグった時の神頼み。',
      'og:description': 'バグった時の神頼み。',
      lang: 'ja',
      theme_color: "#444444",
      background_color: "#000000",
      display: "standalone",
      scope: "/",
      start_url: "/"
    }
  },

  // Build Configuration (https://go.nuxtjs.dev/config-build)
  build: {
    // three.js(おみくじのサイバー弾き盤)は新しい書き方(?. など)を使っていて、
    // Nuxt 2 の webpack 4 では読めないので babel を通す(nostr-tools と、それが使う @noble・@scure も同じ)
    transpile: ['three', 'nostr-tools', '@noble/hashes', '@noble/curves', '@noble/ciphers', '@scure/base'],
  },

  markdownit: {
    injected: true,   // $mdを使ってどこからでも使えるようになる
    breaks: true      // 改行を<br>に変換してくれる
  },
}
