// The sidebar: groups in order, each page's title is its sidebar label. A page's body is `content/<path>.mdx`, rendered
// by the route of the same path; `/` is `src/routes/index.tsx`. `summary` is the page's line in llms.txt; `headline` and
// `description` are what search results and link previews show; `card` is the address or command on its preview image.
export type Card = { kind: 'local' | 'online' | 'command'; text: string };

export const pageGroups = [
  {
    title: 'Start',
    pages: [
      {
        path: '/',
        title: 'Overview',
        summary: 'What dcp does, the problems it solves, and a two-minute start.',
        headline: 'Real HTTPS addresses for your local dev servers',
        description: 'dcp gives each dev server a trusted https://app.localhost name and a stable link online through Tailscale or Cloudflare Tunnel: webhooks, OAuth, sharing.',
        card: { kind: 'online', text: 'https://bigfoot.tail1234.ts.net/web/' },
      },
      {
        path: '/installation',
        title: 'Install',
        summary: 'Install dcp, set up local HTTPS once, and connect Tailscale or Cloudflare for online URLs.',
        headline: 'Install dcp: local HTTPS names and online links',
        description: 'Install dcp with Homebrew or npm, trust its local certificate once, and connect Tailscale or Cloudflare. About two minutes to HTTPS names and online links.',
        card: { kind: 'command', text: 'brew install meabed/tap/dcp' },
      },
    ],
  },
  {
    title: 'Workflows',
    pages: [
      {
        path: '/local-https',
        title: 'Local HTTPS names',
        summary: 'dcp run: https://<name>.localhost for an app on this machine, with a trusted certificate.',
        headline: 'Local HTTPS for dev servers at https://<name>.localhost',
        description: 'Run any dev server at https://<name>.localhost with a certificate your browser trusts: secure cookies, service workers and passkeys work like production.',
        card: { kind: 'local', text: 'https://web.acme.localhost' },
      },
      {
        path: '/share',
        title: 'Share online',
        summary: 'dcp status: one stable URL per dev server through Tailscale (public Funnel or tailnet-only Serve) and Cloudflare (your own domain).',
        headline: 'Share a local dev server online with Tailscale or Cloudflare Tunnel',
        description: 'A stable link for each dev server: public or private through Tailscale Funnel and Serve, or on your own domain through Cloudflare Tunnel. Same URL every day.',
        card: { kind: 'online', text: 'https://web-bigfoot.example.com' },
      },
      {
        path: '/webhooks',
        title: 'Webhooks & OAuth callbacks',
        summary: 'Point Stripe, GitHub, Slack or an OAuth provider at your laptop once, at a URL that stays the same.',
        headline: 'Test webhooks and OAuth callbacks on localhost with a stable URL',
        description: 'Point Stripe, GitHub and Slack webhooks or a Google or GitHub OAuth callback at your laptop once, at a URL that stays the same across reboots and networks.',
        card: { kind: 'online', text: 'https://bigfoot.tail1234.ts.net/api/webhooks/stripe' },
      },
      {
        path: '/agents',
        title: 'Use with AI agents',
        summary: 'A prompt and an AGENTS.md section that teach a coding agent to run and share apps with dcp.',
        headline: 'Run and share dev servers from AI coding agents',
        description: 'A prompt and an AGENTS.md section that let coding agents run dev servers by name, find what runs with dcp ls --json, and hand you links that open anywhere.',
        card: { kind: 'command', text: 'dcp ls --json' },
      },
      {
        path: '/desktop',
        title: 'Desktop app',
        summary: 'The menu-bar app: the same sharing without a terminal.',
        headline: 'Dev Code Proxy desktop: your dev servers in the menu bar',
        description: 'A native menu-bar app for dcp: every dev server with its local and online links, copy or open each, turn Tailscale and Cloudflare on or off, stop an app.',
        card: { kind: 'command', text: 'brew install --cask meabed/tap/dcp' },
      },
    ],
  },
  {
    title: 'Reference',
    pages: [
      {
        path: '/commands',
        title: 'Commands',
        summary: 'Every command and flag.',
        headline: 'dcp CLI reference: every command and flag',
        description: 'Every dcp command and flag: status, ls, url, open, check, tailscale, cloudflare, run, restart, reload, doctor, stats and logs, with what each prints.',
        card: { kind: 'command', text: 'dcp status --watch' },
      },
      {
        path: '/configuration',
        title: 'Configuration',
        summary: 'Saved defaults in ~/.dcp/config.json and the host header.',
        headline: 'dcp configuration: ~/.dcp/config.json, credentials and projects',
        description: 'Machine settings in ~/.dcp/config.json, Cloudflare credentials in ~/.dcp/secrets.json, a project name and port in .dcp.json: every option and its default.',
        card: { kind: 'command', text: 'dcp configure' },
      },
      {
        path: '/logs-and-stats',
        title: 'Logs and stats',
        summary: 'dcp stats and dcp logs: requests, failures and latency per name, updates and rollbacks, kept on your machine.',
        headline: 'dcp stats and logs: requests, failures and latency per app',
        description: 'Requests, failures and latency per app name, proxy updates and rollbacks: kept on your machine with nothing to turn on, read with dcp stats and dcp logs.',
        card: { kind: 'command', text: 'dcp stats' },
      },
      {
        path: '/how-it-works',
        title: 'How it works',
        summary: 'Discovery, routing, the local proxy, certificates and the boot service.',
        headline: 'How dcp works: discovery, routing, certificates and tunnels',
        description: 'How dcp finds dev servers, routes https://<name>.localhost, issues certificates, shares through Tailscale Funnel or Cloudflare Tunnel, and repairs itself.',
        card: { kind: 'local', text: 'https://api.acme.localhost' },
      },
      {
        path: '/troubleshooting',
        title: 'Troubleshooting',
        summary: 'Symptoms and the command that fixes each.',
        headline: 'Troubleshooting dcp: each symptom and the command that fixes it',
        description: 'Fix local HTTPS, certificate, Tailscale Funnel and Cloudflare Tunnel problems: dcp doctor and dcp status name each problem and the command that fixes it.',
        card: { kind: 'command', text: 'dcp doctor' },
      },
    ],
  },
] as const satisfies readonly { title: string; pages: readonly { path: string; title: string; summary: string; headline: string; description: string; card: Card }[] }[];

type Page = (typeof pageGroups)[number]['pages'][number];

export const pages = pageGroups.flatMap((group): readonly Page[] => group.pages);

export const siteName = 'dev-code-proxy';
export const siteUrl = 'https://dev-code-proxy.com';
export const repoUrl = 'https://github.com/meabed/dev-code-proxy';

// `/` → `index`, `/local-https` → `local-https`: the page's preview image is `/og/<slug>.png`.
export const pageSlug = (path: string) => (path === '/' ? 'index' : path.slice(1));
export const pageUrl = (path: string) => `${siteUrl}${path === '/' ? '' : path}`;

const softwareApplication = {
  '@type': 'SoftwareApplication',
  '@id': `${siteUrl}/#software`,
  name: 'dev-code-proxy',
  alternateName: 'dcp',
  description: pages[0]!.description,
  url: siteUrl,
  applicationCategory: 'DeveloperApplication',
  applicationSubCategory: 'Command-line tool',
  operatingSystem: 'macOS, Linux, Windows',
  license: `${repoUrl}/blob/master/LICENSE`,
  codeRepository: repoUrl,
  downloadUrl: 'https://www.npmjs.com/package/dev-code-proxy',
  installUrl: `${siteUrl}/installation`,
  image: `${siteUrl}/og/index.png`,
  offers: { '@type': 'Offer', price: '0', priceCurrency: 'USD' },
  author: { '@type': 'Person', name: 'Mohamed Meabed', url: 'https://github.com/meabed' },
};

// <title>, description, canonical URL, Open Graph and X cards, and JSON-LD: the software on the home page, an article and
// its breadcrumb on every docs page.
export function pageHead(path: Page['path']) {
  const page = pages.find((candidate) => candidate.path === path)!;
  const group = pageGroups.find((candidate) => candidate.pages.some((item) => item.path === path))!;
  const url = pageUrl(path);
  // The brand goes last, and only where it fits in the ~65 characters a result shows.
  const title = path === '/' ? `${siteName}: ${page.headline}` : `${page.headline}${page.headline.length <= 48 ? ` – ${siteName}` : ''}`;
  const image = `${siteUrl}/og/${pageSlug(path)}.png`;
  const graph =
    path === '/'
      ? [{ '@type': 'WebSite', '@id': `${siteUrl}/#website`, name: siteName, url: siteUrl, description: page.description }, softwareApplication]
      : [
          {
            '@type': 'TechArticle',
            headline: page.headline,
            description: page.description,
            url,
            image,
            inLanguage: 'en',
            isPartOf: { '@type': 'WebSite', '@id': `${siteUrl}/#website`, name: siteName, url: siteUrl },
            about: { '@id': `${siteUrl}/#software` },
            author: softwareApplication.author,
          },
          {
            '@type': 'BreadcrumbList',
            itemListElement: [
              { '@type': 'ListItem', position: 1, name: siteName, item: siteUrl },
              { '@type': 'ListItem', position: 2, name: group.title, item: pageUrl(group.pages[0].path) },
              { '@type': 'ListItem', position: 3, name: page.title, item: url },
            ],
          },
        ];
  return {
    meta: [
      { title },
      { name: 'description', content: page.description },
      { property: 'og:type', content: path === '/' ? 'website' : 'article' },
      { property: 'og:url', content: url },
      { property: 'og:title', content: page.headline },
      { property: 'og:description', content: page.description },
      { property: 'og:image', content: image },
      { property: 'og:image:width', content: '1200' },
      { property: 'og:image:height', content: '630' },
      { property: 'og:image:alt', content: `${page.headline}: ${page.card.text}` },
      { name: 'twitter:title', content: page.headline },
      { name: 'twitter:description', content: page.description },
      { name: 'twitter:image', content: image },
    ],
    links: [{ rel: 'canonical', href: url }],
    scripts: [{ type: 'application/ld+json', children: JSON.stringify({ '@context': 'https://schema.org', '@graph': graph }) }],
  };
}
