# lanchat relay

The small program that lets lanchat rooms work over the internet. It runs on
Cloudflare's free plan and passes encrypted messages between people in the same
room. It can't read them, and it stores nothing.

lanchat already comes with a relay set up, so you only need this page to run
your own. One person sets it up once. Everyone else only needs `lanchat`.

## Put it online

You need [Node.js](https://nodejs.org) 22 or newer and a free
[Cloudflare account](https://dash.cloudflare.com/sign-up). No payment card is
required.

```sh
cd relay
npm install
npx wrangler login     # opens your browser to sign in
npx wrangler deploy
```

The first deploy may ask you to choose a `workers.dev` name. When it finishes,
it prints the relay's address, such as `https://lanchat.yourname.workers.dev`.
A brand-new address can take several minutes to start working, while Cloudflare
issues its security certificate.

Try it:

```sh
lanchat share -relay https://lanchat.yourname.workers.dev
```

### Make it the default

So that nobody has to type `-relay`, do one of these:

- **For yourself:** set `LANCHAT_RELAY` to your address in your shell profile.
- **For everyone using your own build of lanchat:** set `defaultRelay` in
  [`cmd/lanchat/main.go`](../cmd/lanchat/main.go) to your address. They then all
  share your relay's free daily limit.

People who join never need either one, because the link names its relay.

## What the relay can and can't see

| It can see | It can't see |
|---|---|
| A room id (a one-way hash of the link's secret) | Messages, nicknames, or the link's secret |
| Each person's IP address | Who is who |
| When frames are sent, and their size | What they contain |

Cloudflare, as the host, can see the same things. The relay writes no logs of
its own and has request logging switched off in `wrangler.jsonc`.

## Limits

| Limit | Value | Where |
|---|---|---|
| People in one room | 50 | `MAX_PEERS` in `src/index.js` |
| Frame size | 2048 bytes | `MAX_FRAME` |
| Messages per person | 10 a second, after a burst of 100 | `RATE`, `BURST` |
| New connections per IP address (IPv6: per /64) | 60 a minute | `wrangler.jsonc` |

lanchat paces itself to half the message limit, so people never hit it.

**Daily allowance.** The free plan allows
[100,000 requests a day](https://developers.cloudflare.com/durable-objects/platform/pricing/).
Past that, the relay returns errors until 00:00 UTC. You are not charged. Ten
people chatting for 8 hours send about 9,600 "I'm here" pings plus whatever they
type. An idle room with one person in it sends nothing.

**It's open to anyone who knows the address.** They can't read or find your
rooms, but they could use up your daily allowance, and nothing in the relay's own
code can prevent that: even a refused request counts. If it happens, put the relay
on a [custom domain](https://developers.cloudflare.com/workers/configuration/routing/custom-domains/)
and add a rate limiting rule there, which Cloudflare applies before the relay runs.

**Protect the Cloudflare account.** The relay can't read messages, but it does serve
the page people see when they open an invite link in a browser, and that page can
see the link's key. Whoever controls the account controls the page. Turn on
two-factor sign-in. Joining from lanchat itself never loads the page.

## Develop

```sh
npm run dev     # run it locally on http://localhost:8787
npm test        # tests against Cloudflare's local runtime
```

To test the lanchat client against a running local relay, from the repo root:

```sh
LANCHAT_TEST_RELAY=http://localhost:8787 go test ./internal/relay
```

## Take it down

```sh
npx wrangler delete
```

Internet rooms on that address stop working. LAN rooms never use the relay.
