// The figure that explains dcp: two kinds of caller reach the same app on your Mac. A browser on the Mac goes through
// the local HTTPS proxy (green). Anyone online (a phone, a teammate, a Stripe webhook) can open either link (blue): the
// Tailscale one passes Funnel's relays still encrypted and ends at tailscaled on the Mac; the Cloudflare one ends at
// Cloudflare's edge and comes in through cloudflared. dcp routes the first by path and the second by hostname. Packets
// travel to the app. Two drawings of the same graph: wide (a row) and narrow (a column); the container picks one.
// Motion is SVG-native (animateMotion) and stops under reduced motion.

type Lane = 'local' | 'online';
type Box = { x: number; y: number; w: number; h: number };
type Node = Box & { lane: Lane | 'app'; title: string; lines: string[]; icon: IconName; mono?: number };
type Route = { lane: Lane; d: string; delay: number };
type Track = { lane: Lane; d: string };
// tracks are drawn once each; routes are what packets travel (a track may carry several).
type Layout = { width: number; height: number; mac: Box; macLabel: { x: number; y: number }; browser: Box; callers: Box[]; nodes: Node[]; tracks: Track[]; routes: Route[]; hub?: { x: number; y: number } };

type IconName = 'lock' | 'globe' | 'cloud' | 'tunnel' | 'route' | 'server' | 'card' | 'phone' | 'person' | 'laptop';

const callers: { title: string; detail: string; icon: IconName }[] = [
  { title: 'Your phone', detail: 'on mobile data', icon: 'phone' },
  { title: 'A teammate', detail: 'reviewing your branch', icon: 'person' },
  { title: 'Stripe webhook', detail: 'POST /webhooks/stripe', icon: 'card' },
];

const tone = {
  local: 'var(--local)',
  online: 'var(--accent)',
  app: 'var(--fg-strong)',
};

// The same drawing as website/public/readme/flow-*.svg (scripts/readme-art.mjs), which the README embeds. Each caller
// joins the others at one point and can take either link from there.
const toHub = (y: number) => `M304 ${y} C324 ${y} 324 330 344 330`;
const viaTailscale = 'C356 330 356 260 368 260 M558 260 H600 M810 260 C830 260 830 336 846 336';
const viaCloudflare = 'C356 330 356 443 368 443 M558 443 H600 M810 443 C830 443 830 380 846 380';
const routerToApp = 'M1018 355 C1032 355 1032 252 1046 252';
const localLane = 'M304 96 H600 M810 103 C930 103 930 212 1046 212';
const callerY = [264, 332, 400];
const wide: Layout = {
  width: 1240,
  height: 528,
  mac: { x: 578, y: 16, w: 646, h: 496 },
  macLabel: { x: 600, y: 44 },
  browser: { x: 24, y: 28, w: 280, h: 136 },
  callers: [
    { x: 24, y: 236, w: 280, h: 56 },
    { x: 24, y: 304, w: 280, h: 56 },
    { x: 24, y: 372, w: 280, h: 56 },
  ],
  nodes: [
    { lane: 'local', x: 600, y: 64, w: 210, h: 78, title: 'dcp proxy', lines: ['port 443, from boot', 'a certificate per name'], icon: 'lock' },
    { lane: 'online', x: 368, y: 216, w: 190, h: 88, title: 'Tailscale Funnel', lines: ['bigfoot.tail1234.ts.net', 'relays it, still encrypted'], icon: 'globe', mono: 0 },
    { lane: 'online', x: 368, y: 399, w: 190, h: 88, title: 'Cloudflare', lines: ['*-bigfoot.example.com', 'TLS ends at the edge'], icon: 'cloud', mono: 0 },
    { lane: 'online', x: 600, y: 221, w: 210, h: 78, title: 'tailscaled', lines: ['Funnel on port 443', 'TLS ends on your Mac'], icon: 'globe' },
    { lane: 'online', x: 600, y: 404, w: 210, h: 78, title: 'cloudflared', lines: ['tunnel dcp-bigfoot', 'outbound only, no open port'], icon: 'tunnel', mono: 0 },
    { lane: 'online', x: 846, y: 306, w: 172, h: 98, title: 'dcp', lines: ['/api/ → by path', 'api-acme-… → by host', "to the app's port"], icon: 'route' },
    { lane: 'app', x: 1046, y: 176, w: 160, h: 104, title: 'api', lines: ['bun dev', '127.0.0.1:4100'], icon: 'server', mono: 1 },
  ],
  tracks: [
    { lane: 'local', d: localLane },
    ...callerY.map((y): Track => ({ lane: 'online', d: toHub(y) })),
    { lane: 'online', d: `M344 330 ${viaTailscale}` },
    { lane: 'online', d: `M344 330 ${viaCloudflare}` },
    { lane: 'online', d: routerToApp },
  ],
  routes: [
    { lane: 'local', d: localLane, delay: 0 },
    ...(
      [
        [0, viaTailscale, 0.6],
        [2, viaCloudflare, 1.5],
        [1, viaTailscale, 2.4],
        [0, viaCloudflare, 3.3],
        [2, viaTailscale, 4.2],
        [1, viaCloudflare, 5.1],
      ] as const
    ).map(([caller, via, delay]): Route => ({ lane: 'online', d: `${toHub(callerY[caller] ?? 0)} ${via} ${routerToApp}`, delay })),
  ],
  hub: { x: 344, y: 330 },
};

const narrow: Layout = {
  width: 420,
  height: 820,
  mac: { x: 4, y: 236, w: 412, h: 576 },
  macLabel: { x: 24, y: 268 },
  browser: { x: 4, y: 8, w: 200, h: 120 },
  callers: [
    { x: 216, y: 8, w: 200, h: 62 },
    { x: 216, y: 80, w: 200, h: 62 },
    { x: 216, y: 152, w: 200, h: 62 },
  ],
  nodes: [
    { lane: 'local', x: 15, y: 300, w: 178, h: 74, title: 'dcp proxy', lines: ['port 443, from boot', 'a cert per name'], icon: 'lock' },
    { lane: 'online', x: 227, y: 300, w: 178, h: 74, title: 'Online', lines: ['Tailscale Funnel, or', 'a Cloudflare Tunnel'], icon: 'globe' },
    { lane: 'online', x: 227, y: 450, w: 178, h: 74, title: 'dcp', lines: ['by path or hostname', 'found by its port'], icon: 'route' },
    { lane: 'app', x: 110, y: 660, w: 200, h: 96, title: 'api', lines: ['bun dev', '127.0.0.1:4100'], icon: 'server', mono: 1 },
  ],
  tracks: [
    { lane: 'local', d: 'M104 128 V300 M104 374 V560 C104 610 160 620 160 660' },
    { lane: 'online', d: 'M316 214 V300 M316 374 V450 M316 524 V560 C316 610 260 620 260 660' },
  ],
  routes: [
    { lane: 'local', d: 'M104 128 V300 M104 374 V560 C104 610 160 620 160 660', delay: 0 },
    { lane: 'online', d: 'M316 214 V300 M316 374 V450 M316 524 V560 C316 610 260 620 260 660', delay: 1.2 },
  ],
};

const iconPaths: Record<IconName, string> = {
  lock: 'M7 11V8a5 5 0 0 1 10 0v3M6 11h12v9H6z',
  globe: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18M3 12h18M12 3c2.6 2.8 2.6 15.2 0 18M12 3c-2.6 2.8-2.6 15.2 0 18',
  cloud: 'M7 18a5 5 0 0 1-.6-9.96A6 6 0 0 1 18 9a4.5 4.5 0 0 1-.5 9z',
  tunnel: 'M4 20V11a8 8 0 0 1 16 0v9M8 20v-8a4 4 0 0 1 8 0v8',
  route: 'M6 4v16M6 8h8a4 4 0 0 1 4 4v8M14 16l4 4 4-4',
  server: 'M5 4h14v7H5zM5 13h14v7H5zM8 7.5h.01M8 16.5h.01',
  card: 'M3 6h18v12H3zM3 10h18M7 15h4',
  phone: 'M8 2h8a1 1 0 0 1 1 1v18a1 1 0 0 1-1 1H8a1 1 0 0 1-1-1V3a1 1 0 0 1 1-1zM11 18h2',
  person: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4 21a8 8 0 0 1 16 0',
  laptop: 'M5 5h14v10H5zM2 19h20',
};

// A box as SVG rect attributes.
function rectOf({ x, y, w, h }: Box) {
  return { x, y, width: w, height: h };
}

function Icon({ name, x, y, size, color }: { name: IconName; x: number; y: number; size: number; color: string }) {
  return <path d={iconPaths[name]} transform={`translate(${x} ${y}) scale(${size / 24})`} fill='none' stroke={color} strokeWidth={(1.8 * 24) / size} strokeLinecap='round' strokeLinejoin='round' vectorEffect='non-scaling-stroke' />;
}

function Drawing({ layout, className }: { layout: Layout; className: string }) {
  const { browser, mac } = layout;
  const big = layout === wide;
  return (
    <svg viewBox={`0 0 ${layout.width} ${layout.height}`} className={className} role='img' aria-hidden='true'>
      {/* Your Mac: everything dcp runs is inside this outline. */}
      <rect {...rectOf(mac)} rx={22} fill='var(--paper-2)' stroke='var(--border-strong)' strokeDasharray='6 6' />
      <Icon name='laptop' x={layout.macLabel.x} y={layout.macLabel.y - 16} size={20} color='var(--muted)' />
      <text x={layout.macLabel.x + 28} y={layout.macLabel.y} fill='var(--muted)' fontSize={14} fontWeight={600}>
        Your Mac
      </text>

      {/* The lanes, under the nodes: a quiet track, and a brighter dash that drifts toward the app. */}
      {layout.tracks.map((track) => (
        <g key={track.d}>
          <path d={track.d} fill='none' stroke={tone[track.lane]} strokeOpacity={0.22} strokeWidth={6} strokeLinecap='round' />
          <path d={track.d} fill='none' stroke={tone[track.lane]} strokeWidth={1.6} strokeDasharray='2 9' strokeLinecap='round' className='flow-dash' />
        </g>
      ))}
      {layout.hub && (
        <>
          <circle cx={layout.hub.x} cy={layout.hub.y} r={4.5} fill='var(--accent)' />
          <text x={layout.hub.x + 22} y={layout.hub.y + 26} fill='var(--muted)' fontSize={12}>
            either link works
          </text>
        </>
      )}

      {/* Requests travel to the app, passing under each node that handles them: each crosses its whole path in the first
          two thirds of a 5.4-second cycle, then rests unseen. */}
      {layout.routes.map((route) => (
        <g key={`packets-${route.d}-${route.delay}`} className='flow-packets'>
          <circle r={5.5} fill={tone[route.lane]} opacity={0}>
            <animateMotion dur='5.4s' begin={`${route.delay}s`} repeatCount='indefinite' path={route.d.replaceAll(/ M/g, ' L')} keyPoints='0;1;1' keyTimes='0;0.66;1' calcMode='linear' />
            <animate attributeName='opacity' values='0;1;1;0;0' keyTimes='0;0.04;0.6;0.66;1' dur='5.4s' begin={`${route.delay}s`} repeatCount='indefinite' />
          </circle>
        </g>
      ))}
      {/* A browser window on this Mac, with the local name in its address bar. */}
      <g>
        <rect {...rectOf(browser)} rx={12} fill='var(--paper)' stroke='var(--border-strong)' />
        {[0, 1, 2].map((dot) => (
          <circle key={dot} cx={browser.x + 18 + dot * 13} cy={browser.y + 17} r={4} fill='var(--border-strong)' />
        ))}
        <rect x={browser.x + 12} y={browser.y + 32} width={browser.w - 24} height={30} rx={15} fill='var(--paper-2)' stroke='var(--border)' />
        <Icon name='lock' x={browser.x + 21} y={browser.y + 39} size={15} color='var(--local)' />
        <text x={browser.x + 42} y={browser.y + 52} fill='var(--fg-strong)' fontSize={big ? 11 : 10.5} fontFamily='var(--font-address)' fontWeight={500}>
          {big ? 'https://api.acme.localhost' : 'api.acme.localhost'}
        </text>
        <rect x={browser.x + 14} y={browser.y + 78} width={browser.w * 0.62} height={8} rx={4} fill='var(--paper-3)' />
        <rect x={browser.x + 14} y={browser.y + 94} width={browser.w * 0.45} height={8} rx={4} fill='var(--paper-3)' />
        <text x={browser.x + 14} y={browser.y + browser.h - 10} fill='var(--muted)' fontSize={12}>
          Browser on this Mac
        </text>
      </g>

      {/* Callers from anywhere: each one a row with what it is and what it sends. */}
      {layout.callers.map((box, index) => {
        const caller = callers[index];
        if (!caller) return null;
        return (
          <g key={caller.title}>
            <rect {...rectOf(box)} rx={10} fill='var(--paper)' stroke='var(--border-strong)' />
            <Icon name={caller.icon} x={box.x + 12} y={box.y + box.h / 2 - 10} size={20} color='var(--accent)' />
            <text x={box.x + 42} y={box.y + box.h / 2 - 3} fill='var(--fg-strong)' fontSize={13} fontWeight={600}>
              {caller.title}
            </text>
            <text x={box.x + 42} y={box.y + box.h / 2 + 13} fill='var(--muted)' fontSize={11.5}>
              {caller.detail}
            </text>
          </g>
        );
      })}

      {/* dcp, Tailscale and the app. */}
      {layout.nodes.map((node) => (
        <g key={node.title}>
          <rect x={node.x} y={node.y} width={node.w} height={node.h} rx={12} fill='var(--paper)' stroke={node.lane === 'app' ? 'var(--fg-strong)' : tone[node.lane]} strokeWidth={node.lane === 'app' ? 1.6 : 1.3} />
          <Icon name={node.icon} x={node.x + 12} y={node.y + 12} size={18} color={tone[node.lane]} />
          <text x={node.x + 38} y={node.y + 26} fill='var(--fg-strong)' fontSize={node.lane === 'app' ? 16 : 14} fontWeight={650}>
            {node.title}
          </text>
          {node.lines.map((line, index) => (
            <text key={line} x={node.x + 14} y={node.y + 26 + (node.lane === 'app' ? 26 : 20) + index * 16} fill='var(--muted)' fontSize={node.mono === index ? 10 : 12} fontFamily={node.mono === index ? 'var(--font-address)' : undefined}>
              {line}
            </text>
          ))}
        </g>
      ))}
    </svg>
  );
}

// The figure with its caption: wide drawing in a wide container, narrow drawing otherwise.
export function RequestFlow() {
  return (
    <figure className='@container my-8'>
      <div className='border-border bg-paper rounded-2xl border p-3 shadow-(--shadow) sm:p-5'>
        <Drawing layout={wide} className='hidden h-auto w-full @4xl:block' />
        <Drawing layout={narrow} className='mx-auto block h-auto w-full max-w-[26rem] @4xl:hidden' />
      </div>
      <figcaption className='text-muted mt-3 flex flex-wrap gap-x-5 gap-y-1.5 text-[0.88rem]'>
        <span className='inline-flex items-center gap-2'>
          <span className='size-2.5 rounded-full bg-local' aria-hidden='true' />
          <span>
            <span className='text-fg-strong font-medium'>Local:</span> only this Mac, through the dcp proxy on port 443
          </span>
        </span>
        <span className='inline-flex items-center gap-2'>
          <span className='bg-accent size-2.5 rounded-full' aria-hidden='true' />
          <span>
            <span className='text-fg-strong font-medium'>Online:</span> anyone with a link, through Tailscale, a Cloudflare Tunnel or both (or only your tailnet), then dcp
          </span>
        </span>
      </figcaption>
      <p className='sr-only'>
        A browser on your Mac opens https://api.acme.localhost; the dcp proxy on port 443 passes the request to the app on 127.0.0.1:4100. Anyone online, a phone, a teammate or a Stripe webhook, can open either link. The Tailscale link,
        https://bigfoot.tail1234.ts.net/api/, passes Funnel's relays still encrypted, TLS ends at tailscaled on your Mac, and dcp sends /api/ to the app. The Cloudflare link, https://api-acme-bigfoot.example.com, ends TLS at Cloudflare's
        edge, the cloudflared tunnel brings the request to your Mac, and dcp picks the app by its hostname.
      </p>
    </figure>
  );
}
