// Runs the real relay in Cloudflare's local runtime and talks to it over real
// WebSockets. Run with `npm test`.
import assert from "node:assert/strict";
import { randomBytes, randomInt } from "node:crypto";
import { after, before, test } from "node:test";
import { fileURLToPath } from "node:url";

import { unstable_startWorker } from "wrangler";

import { network } from "../src/network.js";

// Kept in step with src/index.js: Workers may only export handlers, not constants.
const MAX_PEERS = 50;
const MAX_FRAME = 2048;
const BURST = 100;

let worker;
let base;

before(async () => {
  worker = await unstable_startWorker({
    config: fileURLToPath(new URL("../wrangler.jsonc", import.meta.url)),
    dev: { server: { hostname: "127.0.0.1", port: 0 }, inspector: false, logLevel: "error" },
  });
  base = new URL(await worker.url);
});

after(() => worker?.dispose());

const newRoom = () => randomBytes(32).toString("base64url");

// The connection limit counts by address, and the local runtime remembers it
// from one run to the next, so each test (and each run) visits from its own.
// This only works locally: Cloudflare replaces the header with the real address.
const visitor = () => `198.18.${randomInt(256)}.${randomInt(256)}`;

/** Joins a room and collects everything that arrives. */
async function join(room, from = visitor()) {
  const url = new URL(`/v1/room/${room}`, base);
  url.protocol = "ws:";
  const ws = new WebSocket(url, { headers: { "CF-Connecting-IP": from } });
  ws.binaryType = "arraybuffer";
  const peer = { ws, got: [], closed: null };
  ws.addEventListener("message", (e) => peer.got.push(Buffer.from(e.data)));
  ws.addEventListener("close", (e) => (peer.closed = { code: e.code, reason: e.reason }));
  await new Promise((resolve, reject) => {
    ws.addEventListener("open", resolve, { once: true });
    ws.addEventListener("error", () => reject(new Error("connection refused")), { once: true });
  });
  return peer;
}

async function until(what, check, ms = 5000) {
  const deadline = Date.now() + ms;
  while (!check()) {
    if (Date.now() > deadline) throw new Error(`timed out waiting for ${what}`);
    await new Promise((r) => setTimeout(r, 10));
  }
}

test("a frame reaches everyone else in the room, unchanged, and not the sender", async () => {
  const room = newRoom();
  const [a, b, c] = await Promise.all([join(room), join(room), join(room)]);
  const frame = randomBytes(1232);
  a.ws.send(frame);
  await until("both peers", () => b.got.length === 1 && c.got.length === 1);
  assert.deepEqual(b.got[0], frame);
  assert.deepEqual(c.got[0], frame);
  assert.equal(a.got.length, 0);
  for (const p of [a, b, c]) p.ws.close();
});

test("rooms are isolated from each other", async () => {
  const room = newRoom();
  const [a, b, outsider] = await Promise.all([join(room), join(room), join(newRoom())]);
  a.ws.send(randomBytes(64));
  await until("the room mate", () => b.got.length === 1);
  assert.equal(outsider.got.length, 0);
  for (const p of [a, b, outsider]) p.ws.close();
});

test("late joiners see nothing sent before they arrived", async () => {
  const room = newRoom();
  const [a, b] = await Promise.all([join(room), join(room)]);
  a.ws.send(Buffer.from("before"));
  await until("the first frame", () => b.got.length === 1);
  const late = await join(room);
  a.ws.send(Buffer.from("after"));
  await until("the second frame", () => late.got.length === 1);
  assert.equal(late.got[0].toString(), "after");
  for (const p of [a, b, late]) p.ws.close();
});

test("text, oversized and too-fast senders are disconnected; the room carries on", async () => {
  const room = newRoom();
  const [ok, witness, texter, big, flooder] = await Promise.all(
    Array.from({ length: 5 }, () => join(room)),
  );
  texter.ws.send("hello");
  big.ws.send(randomBytes(MAX_FRAME + 1));
  for (let i = 0; i < BURST * 2; i++) flooder.ws.send(randomBytes(16));
  await until("all three to be closed", () => texter.closed && big.closed && flooder.closed);
  assert.equal(texter.closed.code, 1003);
  assert.equal(big.closed.code, 1009);
  assert.equal(flooder.closed.code, 1008);
  // The flood was cut off near the allowance, not passed on in full.
  assert.ok(witness.got.length >= BURST && witness.got.length < BURST * 1.5, `got ${witness.got.length}`);

  const before = witness.got.length;
  ok.ws.send(Buffer.from("still here"));
  await until("the room to still work", () => witness.got.length === before + 1);
  for (const p of [ok, witness]) p.ws.close();
});

test("a full room refuses new people, and frees the place when someone leaves", async () => {
  const office = visitor(); // the connection limit must have room for all of them
  const room = newRoom();
  const peers = await Promise.all(Array.from({ length: MAX_PEERS }, () => join(room, office)));
  await assert.rejects(join(room, office), /refused/);
  peers[0].ws.close();
  await until("the first peer to leave", () => peers[0].closed);
  peers[0] = await join(room, office);
  for (const p of peers) p.ws.close();
});

test("only well-formed lanchat connections are accepted", async () => {
  const ok = `/v1/room/${newRoom()}`;
  const status = async (path, init) => (await worker.fetch(new URL(path, base), init)).status;
  assert.equal(await status(ok), 426);
  assert.equal(
    await status(ok, { headers: { Upgrade: "websocket", Origin: "https://evil.example" } }),
    403,
  );
  assert.equal(await status("/v1/room/short"), 404);
  assert.equal(await status(ok + "x"), 404);
  assert.equal(await status("/nope"), 404);
  assert.equal(await status("/", { method: "POST" }), 404);
});

test("the landing page cannot send the secret anywhere", async () => {
  const res = await worker.fetch(new URL("/", base));
  assert.equal(res.status, 200);
  const csp = res.headers.get("content-security-policy");
  assert.match(csp, /default-src 'none'/);
  assert.doesNotMatch(csp, /connect-src|img-src|unsafe/);
  assert.equal(res.headers.get("referrer-policy"), "no-referrer");
  const html = await res.text();
  const nonce = /script-src 'nonce-([^']+)'/.exec(csp)[1];
  assert.ok(html.includes(`<script nonce="${nonce}">`));
  assert.doesNotMatch(html, /<(img|link|iframe)|src=/);
});

// Last, because it uses up this address's allowance for the minute.
test("one address cannot open connections without limit", async () => {
  const [opened, one] = [[], visitor()];
  await assert.rejects(async () => {
    for (let i = 0; i < 110; i++) opened.push(await join(newRoom(), one));
  }, /refused/);
  assert.ok(opened.length >= MAX_PEERS, `only ${opened.length} connections were let in`);
  opened.push(await join(newRoom())); // others are not affected
  for (const p of opened) p.ws.close();
});

test("IPv6 connections are counted by network, not by address", () => {
  assert.equal(network("203.0.113.7"), "203.0.113.7");
  assert.equal(network("2001:db8:1:2:3:4:5:6"), "2001:db8:1:2");
  assert.equal(network("2001:0db8:1:2::9"), "2001:db8:1:2");
  assert.equal(network("2001:db8::1"), "2001:db8:0:0");
  assert.equal(network("::1"), "0:0:0:0");
  assert.notEqual(network("2001:db8:1:3::9"), network("2001:db8:1:2::9"));
});
