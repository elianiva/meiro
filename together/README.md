# Meiro listen-together server

A small Cloudflare Worker that runs Meiro's listen-together rooms. It is
written with [Effect](https://effect.website) and deployed with
[Alchemy](https://alchemy.run). Each room is one Durable Object; the host's
and the listeners' WebSockets hibernate between messages, so an idle room
costs almost nothing.

## How a room works

- `POST /rooms` creates a room and returns `{ code, token }`. The code is 6
  characters; the token lets only the creator join as the host.
- `GET /rooms/{code}?token=…` opens the host's WebSocket. The host sends
  `{ track, queue, playing, position }` when playback or its queue changes,
  and every 5 seconds. `queue` holds up to 50 upcoming tracks.
- `GET /rooms/{code}` opens a listener's WebSocket. A listener gets the
  current playback at once, then every update, plus `{ type: "listeners" }`
  counts and `{ type: "ended" }` when the host ends the room.

A room ends when the host leaves. When the host's connection breaks, the room
waits one minute for the host to come back. A room holds up to 50 listeners.
The server keeps no data after a room ends.

## Self-host

Meiro uses `https://meiro-together.elianiva.com` by default. To run your
own, you need Node.js 26, pnpm and a Cloudflare account.

```sh
cd together
pnpm install
pnpm exec alchemy login   # or set CLOUDFLARE_API_TOKEN and CLOUDFLARE_ACCOUNT_ID
pnpm run deploy
```

The deploy prints the Worker's URL. To serve it on your own domain in a zone
of the same account, set `TOGETHER_DOMAIN=together.example.com` before you
deploy.

In Meiro, open Settings → Listen together and enter the URL as the server.
Everyone in a room must use the same server.

## Develop

```sh
pnpm dev         # runs the Worker locally at http://localhost:1337
pnpm check       # formatting and lint
pnpm typecheck
pnpm test
pnpm destroy     # removes the deployed Worker
```

`.github/workflows/together.yml` runs the checks on every change to this
folder, and deploys to meiro-together.elianiva.com from master.
