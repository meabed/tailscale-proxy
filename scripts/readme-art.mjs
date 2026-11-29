#!/usr/bin/env node
// Draws the animated pictures the README, the npm page and the site embed, into website/public/readme/:
//   flow-light.svg, flow-dark.svg          who reaches your app, and through what: local HTTPS, Tailscale, Cloudflare
//   terminal-light.svg, terminal-dark.svg  a terminal session: dcp status, dcp cloudflare on, dcp ls, dcp url
// Plain SVG with CSS and SMIL only (GitHub and npm show them as <img>: no scripts, no web fonts). Under reduced motion
// each one stands still on its last frame. Colours are the site's (website/src/styles/theme.css).
//
//   node scripts/readme-art.mjs      # or: bun scripts/readme-art.mjs
//   bun run art                      # the same, from package.json
import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const out = join(dirname(fileURLToPath(import.meta.url)), "..", "website", "public", "readme");

// oklch(L C h) to #rrggbb, so the pictures carry the site's exact colours without CSS colour level 4.
function hex(l, c, h) {
  const a = c * Math.cos((h * Math.PI) / 180);
  const b = c * Math.sin((h * Math.PI) / 180);
  const L = (l + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const M = (l - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const S = (l - 0.0894841775 * a - 1.291485548 * b) ** 3;
  const rgb = [
    4.0767416621 * L - 3.3077115913 * M + 0.2309699292 * S,
    -1.2684380046 * L + 2.6097574011 * M - 0.3413193965 * S,
    -0.0041960863 * L - 0.7034186147 * M + 1.707614701 * S,
  ];
  return `#${rgb
    .map((v) => {
      const x = Math.min(1, Math.max(0, v));
      const e = x <= 0.0031308 ? 12.92 * x : 1.055 * x ** (1 / 2.4) - 0.055;
      return Math.round(e * 255)
        .toString(16)
        .padStart(2, "0");
    })
    .join("")}`;
}

const themes = {
  light: {
    paper: hex(0.992, 0, 0),
    paper2: hex(0.974, 0.002, 255),
    paper3: hex(0.95, 0.003, 255),
    fg: hex(0.24, 0.012, 256),
    strong: hex(0.17, 0.014, 256),
    muted: hex(0.5, 0.012, 256),
    border: hex(0.915, 0.004, 256),
    borderStrong: hex(0.86, 0.006, 256),
    accent: hex(0.54, 0.17, 256),
    local: hex(0.55, 0.12, 160),
    warning: hex(0.6, 0.15, 75),
    code: hex(0.966, 0.003, 256),
  },
  dark: {
    paper: hex(0.155, 0.012, 256),
    paper2: hex(0.185, 0.013, 256),
    paper3: hex(0.22, 0.014, 256),
    fg: hex(0.9, 0.01, 256),
    strong: hex(0.97, 0.008, 256),
    muted: hex(0.66, 0.012, 256),
    border: hex(0.3, 0.012, 256),
    borderStrong: hex(0.38, 0.015, 256),
    accent: hex(0.74, 0.15, 256),
    local: hex(0.76, 0.13, 160),
    warning: hex(0.8, 0.14, 80),
    code: hex(0.21, 0.014, 256),
  },
};

const sans = `-apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif`;
const mono = `ui-monospace, SFMono-Regular, 'SF Mono', Menlo, Consolas, 'Liberation Mono', monospace`;
const esc = (s) => s.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;");

const icons = {
  lock: "M7 11V8a5 5 0 0 1 10 0v3M6 11h12v9H6z",
  globe: "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18M3 12h18M12 3c2.6 2.8 2.6 15.2 0 18M12 3c-2.6 2.8-2.6 15.2 0 18",
  cloud: "M7 18a5 5 0 0 1-.6-9.96A6 6 0 0 1 18 9a4.5 4.5 0 0 1-.5 9z",
  tunnel: "M4 20V11a8 8 0 0 1 16 0v9M8 20v-8a4 4 0 0 1 8 0v8",
  server: "M5 4h14v7H5zM5 13h14v7H5zM8 7.5h.01M8 16.5h.01",
  route: "M6 4v16M6 8h8a4 4 0 0 1 4 4v8M14 16l4 4 4-4",
  card: "M3 6h18v12H3zM3 10h18M7 15h4",
  phone: "M8 2h8a1 1 0 0 1 1 1v18a1 1 0 0 1-1 1H8a1 1 0 0 1-1-1V3a1 1 0 0 1 1-1zM11 18h2",
  person: "M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4 21a8 8 0 0 1 16 0",
  laptop: "M5 5h14v10H5zM2 19h20",
};
const icon = (name, x, y, size, color) =>
  `<path d="${icons[name]}" transform="translate(${x} ${y}) scale(${size / 24})" fill="none" stroke="${color}" stroke-width="${(1.8 * 24) / size}" stroke-linecap="round" stroke-linejoin="round"/>`;

// ---------------------------------------------------------------------------------------------------------------
// flow: a browser on the Mac reaches the app through the local HTTPS proxy (green). Anyone online (a phone, a teammate,
// a Stripe webhook) can open either link (blue): the Tailscale one comes through Funnel's relays still encrypted and
// ends at tailscaled on the Mac; the Cloudflare one ends at Cloudflare's edge and comes in through cloudflared. dcp
// routes the first by path and the second by hostname, to the same app. Packets ride each lane and a reply rides back.
function flow(t) {
  const W = 1240;
  const H = 528;
  const lane = { local: t.local, online: t.accent, app: t.strong };
  const nodes = [
    { lane: "local", x: 600, y: 64, w: 210, h: 78, icon: "lock", title: "dcp proxy", lines: ["port 443, from boot", "a certificate per name"] },
    { lane: "online", x: 600, y: 221, w: 210, h: 78, icon: "globe", title: "tailscaled", lines: ["Funnel on port 443", "TLS ends on your Mac"] },
    { lane: "online", x: 600, y: 404, w: 210, h: 78, icon: "tunnel", title: "cloudflared", lines: ["tunnel dcp-bigfoot", "outbound only, no open port"], monoLine: 0 },
    { lane: "online", x: 846, y: 306, w: 172, h: 98, icon: "route", title: "dcp", lines: ["/api/ → by path", "api-acme-… → by host", "to the app's port"] },
    { lane: "app", x: 1046, y: 176, w: 160, h: 104, icon: "server", title: "api", lines: ["bun dev", "127.0.0.1:4100"], monoLine: 1 },
    // Outside the Mac: where each link meets the internet.
    { lane: "online", x: 368, y: 216, w: 190, h: 88, icon: "globe", title: "Tailscale Funnel", lines: ["bigfoot.tail1234.ts.net", "relays it, still encrypted"], monoLine: 0 },
    { lane: "online", x: 368, y: 399, w: 190, h: 88, icon: "cloud", title: "Cloudflare", lines: ["*-bigfoot.example.com", "TLS ends at the edge"], monoLine: 0 },
  ];
  const callers = [
    { y: 236, icon: "phone", title: "Your phone", detail: "on mobile data" },
    { y: 304, icon: "person", title: "A teammate", detail: "reviewing your branch" },
    { y: 372, icon: "card", title: "Stripe webhook", detail: "POST /webhooks/stripe" },
  ];
  // Each caller joins the others at one point and can take either link from there.
  const toHub = (y) => `M304 ${y} C324 ${y} 324 330 344 330`;
  const tailscale = "C356 330 356 260 368 260 M558 260 H600 M810 260 C830 260 830 336 846 336";
  const cloudflare = "C356 330 356 443 368 443 M558 443 H600 M810 443 C830 443 830 380 846 380";
  const routerToApp = "M1018 355 C1032 355 1032 252 1046 252";
  const segments = [
    { lane: "local", d: "M304 96 H600 M810 103 C930 103 930 212 1046 212" },
    ...callers.map((c) => ({ lane: "online", d: toHub(c.y + 28) })),
    { lane: "online", d: `M344 330 ${tailscale}` },
    { lane: "online", d: `M344 330 ${cloudflare}` },
    { lane: "online", d: routerToApp },
  ];
  const via = { tailscale, cloudflare };
  const routes = [
    { lane: "local", delay: 0, d: "M304 96 H600 M810 103 C930 103 930 212 1046 212" },
    ...[
      [0, "tailscale", 0.6],
      [2, "cloudflare", 1.5],
      [1, "tailscale", 2.4],
      [0, "cloudflare", 3.3],
      [2, "tailscale", 4.2],
      [1, "cloudflare", 5.1],
    ].map(([i, link, delay]) => ({ lane: "online", delay, d: `${toHub(callers[i].y + 28)} ${via[link]} ${routerToApp}` })),
  ];
  // A path with its jumps joined, so a packet travels under each node it passes.
  const joined = (d) => d.replaceAll(/ M/g, " L");

  const parts = [];
  parts.push(`<rect x="578" y="16" width="646" height="496" rx="22" fill="${t.paper2}" stroke="${t.borderStrong}" stroke-dasharray="6 6"/>`);
  parts.push(icon("laptop", 600, 28, 20, t.muted));
  parts.push(`<text x="628" y="44" class="s" fill="${t.muted}" font-size="14" font-weight="600">Your Mac</text>`);

  for (const r of segments) {
    parts.push(`<path d="${r.d}" fill="none" stroke="${lane[r.lane]}" stroke-opacity=".22" stroke-width="6" stroke-linecap="round"/>`);
    parts.push(`<path class="dash" d="${r.d}" fill="none" stroke="${lane[r.lane]}" stroke-width="1.6" stroke-dasharray="2 9" stroke-linecap="round"/>`);
  }
  parts.push(`<circle cx="344" cy="330" r="4.5" fill="${t.accent}"/>`);
  parts.push(`<text x="366" y="356" class="s" fill="${t.muted}" font-size="12">either link works</text>`);
  for (const r of routes) {
    const c = lane[r.lane];
    // Each packet crosses its whole path in the first two thirds of a 5.4-second cycle, then rests unseen.
    parts.push(
      `<g class="packet"><circle r="5.5" fill="${c}" opacity="0"><animateMotion dur="5.4s" begin="${r.delay}s" repeatCount="indefinite" path="${joined(r.d)}" keyPoints="0;1;1" keyTimes="0;.66;1" calcMode="linear"/><animate attributeName="opacity" values="0;1;1;0;0" keyTimes="0;.04;.6;.66;1" dur="5.4s" begin="${r.delay}s" repeatCount="indefinite"/></circle></g>`,
    );
  }

  // The browser on this Mac, with the local name in its address bar.
  parts.push(`<rect x="24" y="28" width="280" height="136" rx="12" fill="${t.paper}" stroke="${t.borderStrong}"/>`);
  for (const i of [0, 1, 2]) parts.push(`<circle cx="${42 + i * 13}" cy="45" r="4" fill="${t.borderStrong}"/>`);
  parts.push(`<rect x="36" y="60" width="256" height="30" rx="15" fill="${t.paper2}" stroke="${t.border}"/>`);
  parts.push(icon("lock", 45, 67, 15, t.local));
  parts.push(`<text x="66" y="80" class="m" fill="${t.strong}" font-size="12.5" font-weight="500">https://api.acme.localhost</text>`);
  parts.push(`<rect x="38" y="106" width="174" height="8" rx="4" fill="${t.paper3}"/><rect x="38" y="122" width="126" height="8" rx="4" fill="${t.paper3}"/>`);
  parts.push(`<text x="38" y="154" class="s" fill="${t.muted}" font-size="12">Browser on this Mac</text>`);

  for (const c of callers) {
    parts.push(`<rect x="24" y="${c.y}" width="280" height="56" rx="10" fill="${t.paper}" stroke="${t.borderStrong}"/>`);
    parts.push(icon(c.icon, 36, c.y + 18, 20, t.accent));
    parts.push(`<text x="66" y="${c.y + 25}" class="s" fill="${t.strong}" font-size="13.5" font-weight="600">${esc(c.title)}</text>`);
    parts.push(`<text x="66" y="${c.y + 42}" class="s" fill="${t.muted}" font-size="12">${esc(c.detail)}</text>`);
  }

  for (const n of nodes) {
    const app = n.lane === "app";
    parts.push(`<rect x="${n.x}" y="${n.y}" width="${n.w}" height="${n.h}" rx="12" fill="${t.paper}" stroke="${lane[n.lane]}" stroke-width="${app ? 1.6 : 1.3}"/>`);
    parts.push(icon(n.icon, n.x + 12, n.y + 12, 18, lane[n.lane]));
    parts.push(`<text x="${n.x + 38}" y="${n.y + 26}" class="s" fill="${t.strong}" font-size="${app ? 16 : 14}" font-weight="650">${esc(n.title)}</text>`);
    n.lines.forEach((line, i) =>
      parts.push(
        `<text x="${n.x + 14}" y="${n.y + (app ? 54 : 50) + i * 18}" class="${n.monoLine === i ? "m" : "s"}" fill="${t.muted}" font-size="${n.monoLine === i ? 11.5 : 12}">${esc(line)}</text>`,
      ),
    );
  }

  // The legend: what each colour means.
  parts.push(`<circle cx="31" cy="474" r="5" fill="${t.local}"/><text x="44" y="478" class="s" fill="${t.fg}" font-size="13"><tspan font-weight="600" fill="${t.strong}">Local</tspan>  only this Mac</text>`);
  parts.push(`<circle cx="31" cy="500" r="5" fill="${t.accent}"/><text x="44" y="504" class="s" fill="${t.fg}" font-size="13"><tspan font-weight="600" fill="${t.strong}">Online</tspan>  anyone with a link (or only your tailnet)</text>`);

  const css = `.s{font-family:${sans}}.m{font-family:${mono}}.dash{animation:dash 1.4s linear infinite}@keyframes dash{to{stroke-dashoffset:-11}}@media (prefers-reduced-motion:reduce){.dash{animation:none}.packet{display:none}}`;
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${W} ${H}" width="${W}" height="${H}" role="img" aria-labelledby="t d"><title id="t">How requests reach your dev server with dcp</title><desc id="d">A browser on your Mac opens https://api.acme.localhost and the dcp proxy on port 443 passes it to the app on 127.0.0.1:4100. Anyone online, a phone, a teammate or a Stripe webhook, can open either link: the Tailscale link passes through Funnel's relays still encrypted and its TLS ends at tailscaled on your Mac; the Cloudflare link's TLS ends at Cloudflare's edge and the request comes in through the cloudflared tunnel. dcp routes the first by path and the second by hostname, to the same app.</desc><style>${css}</style><rect width="${W}" height="${H}" rx="18" fill="${t.paper}"/>${parts.join("")}</svg>\n`;
}

// ---------------------------------------------------------------------------------------------------------------
// terminal: three scenes that type themselves out, each one cleared for the next. A command types character by
// character (a cover slides off it with the cursor on its edge); its output appears line by line. CSS only, so
// reduced motion leaves the last scene standing.
const CYCLE = 26; // seconds for the whole loop

function terminal(t) {
  const W = 920;
  const pad = 24;
  const top = 44;
  const lh = 20;
  const cw = 7.53; // a monospace character at 12.5px (0.602em), for the typing cover
  const colour = { p: t.accent, c: t.strong, o: t.fg, m: t.muted, g: t.local, b: t.accent, w: t.warning, h: t.muted };

  // A line is segments of [class, text]. Scenes: [start, end] in seconds, a command, its output lines.
  const scenes = [
    {
      at: 0.6,
      until: 8.2,
      cmd: "dcp status",
      out: [
        [["m", "dcp 4.6.0 on bigfoot"]],
        [],
        [["o", "  Local HTTPS   "], ["g", "✓ running"], ["o", "   up 2h · "], ["g", "https://dcp.localhost"]],
        [["o", "  Tailscale     "], ["g", "✓ online"], ["o", "    anyone with a link · 2 apps · "], ["b", "https://bigfoot.tail1234.ts.net"]],
        [["o", "  Cloudflare    "], ["m", "off"], ["m", "         turn it on: "], ["c", "dcp cloudflare on --zone example.com"]],
        [],
        [["m", "  APPS (2)   PORT   LINK        URL"]],
        [["o", "  api.acme   4100   "], ["m", "local       "], ["g", "https://api.acme.localhost"]],
        [["o", "                    "], ["m", "tailscale   "], ["b", "https://bigfoot.tail1234.ts.net/api/"]],
        [],
        [["o", "  web.acme   5173   "], ["m", "local       "], ["g", "https://web.acme.localhost"]],
        [["o", "                    "], ["m", "tailscale   "], ["b", "https://bigfoot.tail1234.ts.net/web/"]],
      ],
    },
    {
      at: 8.8,
      until: 18.2,
      cmd: "dcp cloudflare on --zone example.com --env-file .env",
      out: [
        [["m", "→ checking the account API token from .env: zone example.com, its tunnels and DNS…"]],
        [["g", "✓"], ["o", " account API token works: zone example.com (active) in the account Acme"]],
        [["g", "✓"], ["o", " saved them to ~/.dcp/secrets.json (only you can read it)"]],
        [["g", "✓"], ["o", " cloudflare on: every app at <app>-bigfoot.example.com"]],
        [["m", "→ the local HTTPS proxy sets up the tunnel dcp-bigfoot, a DNS record per app and the connector…"]],
        [["o", "  "], ["g", "✓"], ["o", " tunnel dcp-bigfoot: healthy, 4 connections (fra06, ams01), 2 apps"]],
        [["m", "→ checking each link from the outside (DNS via 1.1.1.1, the certificate, the answer)…"]],
        [["o", "  "], ["g", "✓"], ["o", " "], ["b", "https://api-acme-bigfoot.example.com"], ["o", "  200 · certificate valid until 2027-02-26"]],
        [["o", "  "], ["g", "✓"], ["o", " "], ["b", "https://web-acme-bigfoot.example.com"], ["o", "  200 · certificate valid until 2027-02-26"]],
      ],
    },
    {
      at: 18.8,
      until: CYCLE,
      cmd: "dcp ls api",
      out: [
        [["h", "NAME      PORT  PROVIDER    STATE   URL"]],
        [["o", "api.acme  4100  "], ["g", "local       up      https://api.acme.localhost"]],
        [["o", "api.acme  4100  "], ["b", "tailscale   online  https://bigfoot.tail1234.ts.net/api/"]],
        [["o", "api.acme  4100  "], ["b", "cloudflare  online  https://api-acme-bigfoot.example.com"]],
      ],
      then: {
        cmd: "curl $(dcp url api --cloudflare)/health",
        out: [[["o", '{"ok":true}']]],
      },
    },
  ];

  const pct = (s) => `${((s / CYCLE) * 100).toFixed(2)}%`;
  const keyframes = [];
  const body = [];
  let k = 0;
  // Shown from `from` until `to` (seconds), hidden otherwise. Without animation (reduced motion) only what the last
  // frame shows stays: `still`.
  const showRule = (from, to, still) => {
    const name = `v${k++}`;
    const a = Math.max(from, 0.01);
    keyframes.push(`@keyframes ${name}{0%,${pct(a - 0.01)}{opacity:0}${pct(a)},${pct(Math.min(to, CYCLE) - 0.25)}{opacity:1}${pct(Math.min(to, CYCLE))},100%{opacity:0}}`);
    return `opacity:${still ? 1 : 0};animation:${name} ${CYCLE}s infinite`;
  };
  const line = (y, segs) => `<text x="${pad}" y="${y}" xml:space="preserve">${segs.map(([c, s]) => `<tspan fill="${colour[c]}">${esc(s)}</tspan>`).join("")}</text>`;

  // A typed command: the prompt shows with the scene; the command is uncovered character by character.
  // The cursor stays at its end until `cursorUntil`, when the next command takes it.
  const typed = (y, cmd, at, until, still, cursorUntil = until) => {
    const start = at + 0.35;
    const dur = Math.min(cmd.length * 0.045, 2.2);
    const x0 = pad + 9 * cw; // after "~/acme $ "
    const dist = Math.ceil((cmd.length + 1) * cw);
    const name = `c${k++}`;
    keyframes.push(
      `@keyframes ${name}{0%,${pct(start)}{transform:translateX(0)}${pct(start + dur)},100%{transform:translateX(${dist}px)}}`,
    );
    return (
      `<g style="${showRule(at, until, still)}">${line(y, [["p", "~/acme $ "], ["c", cmd]])}` +
      `<g style="animation:${name} ${CYCLE}s steps(${cmd.length + 1}, end) infinite;transform:translateX(${dist}px)"><rect x="${x0}" y="${y - 14}" width="${W}" height="${lh}" fill="${t.code}"/>` +
      `<g style="${showRule(at, cursorUntil, still && cursorUntil === until)}"><rect class="cursor" x="${x0}" y="${y - 12}" width="${cw}" height="16" fill="${t.strong}"/></g></g></g>`
    );
  };

  for (const s of scenes) {
    const still = s === scenes.at(-1);
    let y = top + 34;
    const typedEnd = s.at + 0.35 + Math.min(s.cmd.length * 0.045, 2.2) + 0.3;
    const at2 = typedEnd + s.out.length * 0.32 + 0.6;
    body.push(typed(y, s.cmd, s.at, s.until, still, s.then ? at2 : s.until));
    y += lh;
    s.out.forEach((segs, i) => {
      if (segs.length) body.push(`<g style="${showRule(typedEnd + i * 0.32, s.until, still)}">${line(y, segs)}</g>`);
      y += lh;
    });
    if (s.then) {
      body.push(typed(y, s.then.cmd, at2, s.until, still));
      y += lh;
      const end2 = at2 + 0.35 + Math.min(s.then.cmd.length * 0.045, 2.2) + 0.3;
      s.then.out.forEach((segs, i) => {
        body.push(`<g style="${showRule(end2 + i * 0.32, s.until, still)}">${line(y, segs)}</g>`);
        y += lh;
      });
    }
  }
  const rows = Math.max(...scenes.map((s) => 1 + s.out.length + (s.then ? 1 + s.then.out.length : 0)));
  const H = top + 34 + rows * lh + 14;

  const css =
    `text{font-family:${mono};font-size:12.5px}.title{font-family:${sans};font-size:12.5px}` +
    `.cursor{animation:blink 1s steps(2,start) infinite}@keyframes blink{to{visibility:hidden}}` +
    keyframes.join("") +
    `@media (prefers-reduced-motion:reduce){*{animation:none!important}}`;
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${W} ${H}" width="${W}" height="${H}" role="img" aria-labelledby="t d"><title id="t">dcp in a terminal</title><desc id="d">dcp status shows local HTTPS and Tailscale online and Cloudflare off. dcp cloudflare on --zone example.com --env-file .env checks the token, saves it, sets up the tunnel and a DNS record per app, and checks each link from the outside. dcp ls api lists the app's local, Tailscale and Cloudflare links, and curl $(dcp url api --cloudflare)/health reaches it.</desc><style>${css}</style>` +
    `<rect x=".5" y=".5" width="${W - 1}" height="${H - 1}" rx="12" fill="${t.code}" stroke="${t.borderStrong}"/>` +
    `<path d="M.5 34.5h${W - 1}" stroke="${t.border}"/><path d="M12.5.5h${W - 25}a12 12 0 0 1 12 12v22h-${W - 1}v-22a12 12 0 0 1 12-12z" fill="${t.paper2}"/>` +
    [0, 1, 2].map((i) => `<circle cx="${20 + i * 16}" cy="17.5" r="5" fill="${t.borderStrong}"/>`).join("") +
    `<text x="${W / 2}" y="22" class="title" text-anchor="middle" fill="${t.muted}">Terminal: dcp</text>` +
    `<clipPath id="screen"><rect x="1" y="35" width="${W - 2}" height="${H - 36}" rx="11"/></clipPath><g clip-path="url(#screen)">${body.join("")}</g></svg>\n`;
}

mkdirSync(out, { recursive: true });
const files = [];
for (const [name, t] of Object.entries(themes)) {
  for (const [kind, draw] of Object.entries({ flow, terminal })) {
    const file = join(out, `${kind}-${name}.svg`);
    const svg = draw(t);
    writeFileSync(file, svg);
    files.push(`  ${(svg.length / 1024).toFixed(1).padStart(5)} KB  ${file}`);
  }
}
console.log(`✓ wrote ${files.length} pictures:\n${files.join("\n")}\nnext: open them in a browser, then commit website/public/readme/`);
