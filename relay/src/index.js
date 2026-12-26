// lanchat relay: passes encrypted frames between people in the same room.
//
// It is deliberately dumb. It cannot read messages (the key lives in the part
// of the invite link that is never sent here), it writes nothing to storage,
// and it does not log rooms or frames. Each room is one Durable Object that
// exists only while somebody is connected to it.
import { DurableObject } from "cloudflare:workers";

import { network } from "./network.js";
import { landingPage } from "./page.js";

/** People allowed in one room at once. */
const MAX_PEERS = 50;

/** Largest frame accepted. lanchat's own frames never exceed 1232 bytes. */
const MAX_FRAME = 2048;

/**
 * Per-connection message allowance: BURST at once, refilled at RATE a second.
 *
 * The counters live only in memory, which a sleeping room loses. That is safe
 * as long as BURST / RATE is at most 10 seconds: a room only sleeps after 10
 * quiet seconds, and by then every allowance would have refilled anyway.
 */
const RATE = 10;
const BURST = 100;

// A room id is 32 bytes of HKDF output in unpadded base64url.
const ROOM_PATH = /^\/v1\/room\/([A-Za-z0-9_-]{43})$/;

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    const room = ROOM_PATH.exec(url.pathname);
    if (room) return joinRoom(request, env, room[1]);
    if (url.pathname === "/" && (request.method === "GET" || request.method === "HEAD")) {
      return landingPage();
    }
    return text("not found", 404);
  },
};

async function joinRoom(request, env, roomID) {
  if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
    return text("this address only accepts lanchat connections", 426);
  }
  // Browsers always send Origin and lanchat never does. Refusing it stops any
  // website from quietly using its visitors to connect here.
  if (request.headers.has("Origin")) {
    return text("browser connections are not supported", 403);
  }
  const key = network(request.headers.get("CF-Connecting-IP") ?? "unknown");
  const { success } = await env.JOIN_LIMIT.limit({ key });
  if (!success) return text("too many connection attempts, try again in a minute", 429);

  return env.ROOMS.getByName(roomID).fetch(request);
}

export class Room extends DurableObject {
  /** @type {WeakMap<WebSocket, {tokens: number, at: number}>} */
  #allowance = new WeakMap();

  async fetch() {
    if (this.ctx.getWebSockets().length >= MAX_PEERS) {
      return text("this room is full", 409);
    }
    const { 0: client, 1: server } = new WebSocketPair();
    // acceptWebSocket (not accept) lets the room sleep between messages while
    // everyone stays connected, which is what keeps this inside the free plan.
    this.ctx.acceptWebSocket(server);
    return new Response(null, { status: 101, webSocket: client });
  }

  webSocketMessage(sender, frame) {
    if (typeof frame === "string") return sender.close(1003, "binary frames only");
    if (frame.byteLength > MAX_FRAME) return sender.close(1009, "frame too large");
    if (!this.#allow(sender)) return sender.close(1008, "sending too fast");

    for (const peer of this.ctx.getWebSockets()) {
      if (peer === sender) continue;
      try {
        peer.send(frame);
      } catch {
        // That peer is mid-disconnect; everyone else still gets the frame.
      }
    }
  }

  webSocketClose(ws) {
    try {
      ws.close();
    } catch {
      // Already fully closed.
    }
  }

  #allow(ws) {
    const now = Date.now();
    const a = this.#allowance.get(ws) ?? { tokens: BURST, at: now };
    a.tokens = Math.min(BURST, a.tokens + ((now - a.at) / 1000) * RATE);
    a.at = now;
    this.#allowance.set(ws, a);
    if (a.tokens < 1) return false;
    a.tokens -= 1;
    return true;
  }
}

function text(body, status) {
  return new Response(body + "\n", {
    status,
    headers: { "Content-Type": "text/plain; charset=utf-8", "Cache-Control": "no-store" },
  });
}
