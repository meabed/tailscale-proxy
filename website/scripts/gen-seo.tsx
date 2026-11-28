import { Resvg } from '@resvg/resvg-js';
// Writes what search engines and link previews read into public/, from the page list in src/lib/pages.ts:
//   og/<slug>.png      the 1200×630 preview image of each page (its headline and the address or command it is about)
//   favicon.ico, apple-touch-icon.png, icon-192.png, icon-512.png, site.webmanifest   from app-icon.svg
//   robots.txt, sitemap.xml (each page's last change from git)
// `bun run build` and `bun run dev` run it first; alone: `bun scripts/gen-seo.tsx` (or `bun run gen:seo`).
import { mkdir } from 'node:fs/promises';
import satori from 'satori';

import { type Card, pageGroups, pages, pageSlug, pageUrl, siteName, siteUrl } from '../src/lib/pages';

import type { ReactNode } from 'react';

const root = `${import.meta.dir}/..`;
const out = `${root}/public`;
const font = (pkg: string, file: string) => Bun.file(`${root}/node_modules/@fontsource/${pkg}/files/${file}`).arrayBuffer();

// The site's light theme (src/styles/theme.css), in hex for the renderer.
const color = { paper: '#fcfcfc', ink: '#0b1016', body: '#1c2025', muted: '#5f646a', border: '#ced1d5', online: '#186cce', local: '#118659' };

const cardStyle = {
  local: { tone: color.local, who: 'Only this machine' },
  online: { tone: color.online, who: 'A link that works from anywhere' },
  command: { tone: color.ink, who: 'One command' },
};

function Icon({ kind }: { kind: Card['kind'] }) {
  const tone = cardStyle[kind].tone;
  const props = { width: 34, height: 34, viewBox: '0 0 24 24', fill: 'none', stroke: tone, strokeWidth: 2.2, strokeLinecap: 'round', strokeLinejoin: 'round' } as const;
  if (kind === 'local') {
    return (
      <svg {...props}>
        <rect x='5' y='11' width='14' height='10' rx='2' />
        <path d='M8 11V7a4 4 0 0 1 8 0v4' />
      </svg>
    );
  }
  if (kind === 'online') {
    return (
      <svg {...props}>
        <circle cx='12' cy='12' r='9' />
        <path d='M3 12h18M12 3c2.5 2.7 2.5 15.3 0 18M12 3c-2.5 2.7-2.5 15.3 0 18' />
      </svg>
    );
  }
  return (
    <svg {...props}>
      <path d='M5 7l5 5-5 5M13 17h6' />
    </svg>
  );
}

// An address or command as the site draws it: an icon in the reach colour and the text in Martian Mono.
function Pill({ card, size }: { card: Card; size: number }) {
  return (
    <div style={{ display: 'flex', alignItems: 'center', gap: 18, alignSelf: 'flex-start', background: '#ffffff', border: `2px solid ${color.border}`, borderRadius: 18, padding: '16px 26px', boxShadow: '0 10px 30px rgba(11,16,22,0.08)' }}>
      <Icon kind={card.kind} />
      <div style={{ display: 'flex', fontFamily: 'Martian Mono', fontSize: size, color: color.ink, letterSpacing: -0.5, whiteSpace: 'nowrap' }}>{card.text}</div>
    </div>
  );
}

// The longest text in a pill sets every pill's size, so two pills on one card match.
const pillSize = (cards: readonly Card[]) => Math.min(32, Math.floor(940 / (Math.max(...cards.map((card) => card.text.length)) * 0.78)));

function OgCard({ group, headline, cards }: { group: string; headline: string; cards: readonly Card[] }) {
  const size = pillSize(cards);
  const last = cards[cards.length - 1]!;
  return (
    <div
      style={{
        width: '100%',
        height: '100%',
        boxSizing: 'border-box',
        display: 'flex',
        flexDirection: 'column',
        padding: '60px 72px 56px',
        fontFamily: 'Inter',
        color: color.ink,
        background: color.paper,
        backgroundImage: 'radial-gradient(circle at 100% 0%, rgba(24,108,206,0.13), rgba(24,108,206,0) 48%), radial-gradient(circle at 0% 100%, rgba(17,134,89,0.08), rgba(17,134,89,0) 42%)',
      }}
    >
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 14 }}>
          <div style={{ width: 18, height: 18, borderRadius: 9, background: color.online, boxShadow: '0 0 0 5px rgba(24,108,206,0.18)' }} />
          <div style={{ fontSize: 30, fontWeight: 600, letterSpacing: -0.6 }}>{siteName}</div>
        </div>
        <div style={{ fontSize: 26, color: color.muted }}>{group}</div>
      </div>
      <div style={{ display: 'flex', flex: 1, flexDirection: 'column', justifyContent: 'center', gap: 34 }}>
        <div style={{ display: 'flex', fontSize: headline.length > 60 ? 58 : headline.length > 44 ? 66 : 76, fontWeight: 800, lineHeight: 1.04, letterSpacing: -2.6, maxWidth: 1056 }}>{headline}</div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          {cards.map((card) => (
            <Pill key={card.text} card={card} size={size} />
          ))}
        </div>
      </div>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', fontSize: 24, color: color.muted }}>
        <div style={{ display: 'flex' }}>dev-code-proxy.com</div>
        <div style={{ display: 'flex', color: cardStyle[last.kind].tone, fontWeight: 600 }}>{cardStyle[last.kind].who}</div>
      </div>
    </div>
  );
}

const fonts = [
  { name: 'Inter', data: await font('inter', 'inter-latin-400-normal.woff'), weight: 400, style: 'normal' },
  { name: 'Inter', data: await font('inter', 'inter-latin-600-normal.woff'), weight: 600, style: 'normal' },
  { name: 'Inter', data: await font('inter', 'inter-latin-800-normal.woff'), weight: 800, style: 'normal' },
  { name: 'Martian Mono', data: await font('martian-mono', 'martian-mono-latin-500-normal.woff'), weight: 500, style: 'normal' },
] as const;

const png = (svg: string, width: number) => new Resvg(svg, { fitTo: { mode: 'width', value: width }, font: { loadSystemFonts: false } }).render().asPng();
const render = async (node: ReactNode) => png(await satori(node, { width: 1200, height: 630, fonts: [...fonts] }), 1200);

await mkdir(`${out}/og`, { recursive: true });
await Promise.all(
  pageGroups.flatMap((group) =>
    group.pages.map(async (page) => {
      // The home page shows both halves: the name on this machine and the link online.
      const cards: readonly Card[] = page.path === '/' ? [{ kind: 'local', text: 'https://web.acme.localhost' }, page.card] : [page.card];
      await Bun.write(`${out}/og/${pageSlug(page.path)}.png`, await render(<OgCard group={page.path === '/' ? 'Docs' : group.title} headline={page.headline} cards={cards} />));
    }),
  ),
);

// Icons from the one SVG: PNGs for touch and install, and a favicon.ico (an ICO that holds a 32-pixel PNG).
const icon = await Bun.file(`${out}/app-icon.svg`).text();
const favicon = png(icon, 32);
const ico = Buffer.alloc(22);
ico.writeUInt16LE(1, 2); // type: icon
ico.writeUInt16LE(1, 4); // one image
ico.writeUInt8(32, 6); // width
ico.writeUInt8(32, 7); // height
ico.writeUInt16LE(1, 10); // colour planes
ico.writeUInt16LE(32, 12); // bits per pixel
ico.writeUInt32LE(favicon.length, 14);
ico.writeUInt32LE(22, 18); // the PNG starts after this header
await Promise.all([
  Bun.write(`${out}/favicon.ico`, Buffer.concat([ico, favicon])),
  Bun.write(`${out}/apple-touch-icon.png`, png(icon, 180)),
  Bun.write(`${out}/icon-192.png`, png(icon, 192)),
  Bun.write(`${out}/icon-512.png`, png(icon, 512)),
  Bun.write(
    `${out}/site.webmanifest`,
    `${JSON.stringify(
      {
        name: siteName,
        short_name: 'dcp',
        description: pages[0]!.description,
        start_url: '/',
        display: 'standalone',
        background_color: color.paper,
        theme_color: color.online,
        icons: [
          { src: '/icon-192.png', sizes: '192x192', type: 'image/png' },
          { src: '/icon-512.png', sizes: '512x512', type: 'image/png' },
          { src: '/app-icon.svg', sizes: 'any', type: 'image/svg+xml' },
        ],
      },
      null,
      2,
    )}\n`,
  ),
]);

// A page changed when its MDX (or, for the home page, its route) last changed in git; no date when git has none.
const lastChange = (path: string) => {
  const file = path === '/' ? 'src/routes/index.tsx' : `content${path}.mdx`;
  const result = Bun.spawnSync(['git', 'log', '-1', '--format=%cs', '--', file], { cwd: root });
  return result.stdout.toString().trim();
};

const sitemap = [
  '<?xml version="1.0" encoding="UTF-8"?>',
  '<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">',
  ...pages.map((page) => {
    const date = lastChange(page.path);
    return `  <url><loc>${pageUrl(page.path)}</loc>${date ? `<lastmod>${date}</lastmod>` : ''}</url>`;
  }),
  '</urlset>',
  '',
].join('\n');

await Promise.all([Bun.write(`${out}/sitemap.xml`, sitemap), Bun.write(`${out}/robots.txt`, `User-agent: *\nAllow: /\n\nSitemap: ${siteUrl}/sitemap.xml\n`)]);

process.stdout.write(`og/: ${pages.length} preview images; icons, site.webmanifest, robots.txt, sitemap.xml (${pages.length} pages)\n`);
