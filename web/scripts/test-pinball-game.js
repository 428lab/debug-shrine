// ミニゲーム「サイバー弾き盤」(omikujiPinball.js の mode: "game")のヘッドレス検証。
//
// 使い方(web/ ディレクトリで実行): node scripts/test-pinball-game.js [--seeds 60]
//
// 確かめること:
// - 結界が無く、玉が真ん中の穴に落ちると 1 つ失う。3 つ失うと over
// - 何もしない(フリッパーを動かさない)と、ほどほどの時間で終わる
// - 近づいた玉をフリッパーで打ち返す bot は、何もしない時より長く遊べて点も多い
// - 点数は出来事の点 × 倍率の合計で、5 の倍数。倍率は 5 まで。サーバーの上限(1 秒 20,000 点 + 20,000)に収まる
// - 数値が壊れない(NaN)
/* eslint-disable no-console */
const assert = require("assert");
const P = require("../components/omikujiPinball");

const args = process.argv.slice(2);
const seeds = Number(args.includes("--seeds") ? args[args.indexOf("--seeds") + 1] : 60);

function mulberry(seed) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

// bot: 玉がフリッパーの近くを下りてきたら、その側を押す。人のように、近づいてきた玉の
// 15% は打ち損ねる(打ち損ねない bot は何分でも落とさない)
function botInput(g) {
  const b = g.ball;
  const input = { left: false, right: false };
  const st = g._bot || (g._bot = { near: false, miss: false });
  if (b.mode !== "table" || b.vy < 60) {
    st.near = false;
    return input; // 下りてくる玉だけ(抱えたままにしない)
  }
  let near = null;
  for (const f of P.FLIPPERS) {
    if (Math.hypot(b.x - (f.x + (f.side === "left" ? 40 : -40)), b.y - (f.y - 8)) < 46) near = f.side;
  }
  if (near && !st.near) st.miss = g.rnd() < 0.15;
  st.near = !!near;
  if (near && !st.miss) input[near] = true;
  return input;
}

function run(seed, useBot) {
  const g = P.newGame({ mode: "game", rnd: mulberry(seed) });
  assert.ok(!g.shapes.find((s) => s.kind === "barrier").active, "結界が残っている");
  const dt = 1 / 60;
  let wall = 0;
  let sum = 0;
  let lost = 0;
  let maxMult = 1;
  const perBall = [0];
  while (g.phase !== "over" && wall < 900) {
    if (g.phase === "ready") {
      P.setPull(g, 0.3 + 0.7 * g.rnd());
      P.launch(g);
    }
    P.step(g, dt, useBot ? botInput(g) : {});
    wall += dt;
    for (const e of g.events.splice(0)) {
      if (e.points) {
        sum += e.points;
        perBall[perBall.length - 1] += e.points;
      }
      if (e.type === "lost") lost++;
      if (e.type === "nextBall") perBall.push(0);
      if (e.mult) maxMult = Math.max(maxMult, e.mult);
    }
    if (g.phase === "lost") P.nextBall(g);
    assert.ok(Number.isFinite(g.ball.x + g.ball.y + g.score), "NaN");
  }
  assert.strictEqual(g.phase, "over", `終わらない seed=${seed} bot=${useBot}`);
  assert.strictEqual(lost, P.GAME_BALLS, "失った玉の数");
  assert.strictEqual(g.score, sum, "点数が出来事の合計と違う");
  assert.strictEqual(g.score % 5, 0, "5 の倍数でない");
  assert.ok(maxMult <= P.GAME_MULT_MAX, "倍率が上限を超えた");
  assert.ok(g.score <= g.playT * 20000 + 20000, `サーバーの上限を超える ${g.score} / ${g.playT}s`);
  return { t: g.playT, score: g.score, maxMult, perBall };
}

const pct = (arr, q) => arr.slice().sort((a, b) => a - b)[Math.min(arr.length - 1, Math.floor(arr.length * q))];
for (const useBot of [false, true]) {
  const rs = [];
  for (let s = 1; s <= seeds; s++) rs.push(run(s, useBot));
  const ts = rs.map((r) => r.t);
  const sc = rs.map((r) => r.score);
  console.log(
    `${useBot ? "bot      " : "何もしない"}: 時間 中央 ${pct(ts, 0.5).toFixed(0)}s (${pct(ts, 0.1).toFixed(0)}〜${pct(ts, 0.9).toFixed(0)}) 点 中央 ${pct(sc, 0.5)} 最大 ${Math.max(...sc)} 倍率最大 ×${Math.max(...rs.map((r) => r.maxMult))}`
  );
  rs.useBot = useBot;
  if (useBot) run.bot = rs;
  else run.idle = rs;
}
const med = (rs, k) => pct(rs.map((r) => r[k]), 0.5);
assert.ok(med(run.idle, "t") < 240, "何もしなくても終わらなさすぎる");
assert.ok(med(run.bot, "t") > med(run.idle, "t"), "フリッパーを使っても長く遊べない");
// 2 個目・3 個目の玉でも点が入る(玉ごとに時間が 0 に戻っても、待ち時間が残らない)
for (const k of [1, 2]) {
  const zero = run.bot.filter((r) => r.perBall[k] === 0).length;
  assert.ok(zero <= run.bot.length * 0.1, `${k + 1} 個目の玉で点が入らない回が多い ${zero}`);
}
console.log("OK");
