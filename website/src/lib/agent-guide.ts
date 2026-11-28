// What the site gives coding agents, in one place: the prompt the copy buttons copy, the section a repo keeps in its
// AGENTS.md, and the llms.txt intro (`scripts/gen-llms.ts` writes /llms.txt and /llms-full.txt from these and the pages).
import { siteUrl } from './pages';

export const llmsIntro = `dev-code-proxy (command: dcp) gives local dev servers real HTTPS addresses. On this machine: https://<name>.localhost for an app started with \`dcp run\`, with a certificate the OS trusts. Online: one stable URL per running dev server, through Tailscale (https://<machine>.<tailnet>.ts.net/<project>/, Funnel public or Serve tailnet only) and, when turned on, a Cloudflare Tunnel under your own domain (https://<app>-<machine>.<zone>), for webhooks, OAuth callbacks, phones and teammates. Open source, one Go binary, macOS, Linux, Windows.`;

export const agentPrompt = `You are working in a project whose dev servers run through dev-code-proxy (dcp). Use it instead of raw ports.

Check the machine first, and fix what is missing:
- \`dcp --version\` (missing: \`brew install meabed/tap/dcp\` or \`npm i -g dev-code-proxy\`)
- \`dcp doctor\` checks both halves and each sharing provider; each ✗ is followed by the command that fixes it, and it exits 1 when one fails.
- \`dcp service install\` fixes local HTTPS; it may ask the user for their password once, so tell them.
- Tailscale sign-in and Funnel are the user's to do in a browser; give them the link doctor prints.

Run an app at a local HTTPS name:
- Start the dev server the usual way (npm run dev, uvicorn, rails s, go run .): dcp finds it and serves it at https://<project folder>.localhost. Never hard-code a port.
- To pick the name, put it in the project: .dcp.json { "name": "<app>.<project>" }, or the "dcp" key of package.json / deno.json, [tool.dcp] in pyproject.toml, [package.metadata.dcp] in Cargo.toml, "extra"."dcp" in composer.json.
- \`dcp ls --json\` lists every app and link, one entry each (name, port, pid, source "found" or "run", dir, provider local/tailscale/cloudflare, url, state up/online/not shared/exited, public); https://dcp.localhost/api/status has them with requests and latency.
- A port is taken by a dev server left running: \`dcp stop <port>\` or \`dcp stop <name>\`, with --yes (there is no terminal to ask in) and --force when it ignores SIGTERM. Stop only servers you started, unless the user says so.
- To run a command through dcp instead (it picks a free port and sets $PORT and $HOST): \`dcp run <name> -- '<command using $PORT and $HOST>'\`, e.g. \`dcp run api.acme -- 'uvicorn main:app --port $PORT --host $HOST'\`.

Share an app online (webhooks, OAuth callbacks, a phone, a teammate):
- Sharing is on by default: the local HTTPS proxy keeps every dev server online through Tailscale (Funnel), after reboots too. \`dcp url <app> --tailscale\` (or \`--cloudflare\`) prints just that URL, e.g. \`curl $(dcp url api --cloudflare)/health\`; it exits 1 when the link is not online yet.
- \`dcp share --json\` says per provider whether it is on and online, and otherwise the problem, the fix and a docs link; \`dcp share --check\` opens every link from the outside (DNS, certificate, HTTP status). Run the fix it names, or hand it to the user when it is theirs (a sign-in, an admin page).
- Cloudflare (a public link under the user's own domain) is off until set up once: \`dcp share cloudflare on --zone <domain> --env-file <file with CLOUDFLARE_API_TOKEN>\`. The token needs Account › Cloudflare Tunnel › Edit and Zone › DNS › Edit; ask the user for it, never invent one.
- \`dcp share tailscale on --tailnet\` limits Tailscale to the tailnet (Serve); \`dcp share off\` turns every provider off. Change these only when the user asks.
- The URL is the same every time on this machine, so register it once with Stripe, GitHub, Slack or an OAuth provider.
- Apps see Host: localhost by default; use \`dcp --forward-host\` when the app builds absolute URLs (OAuth redirects).

Report the URLs you used. Docs for agents: ${siteUrl}/llms-full.txt`;

export const agentsMdSection = `## Local URLs (dev-code-proxy)

- Start apps as usual: dcp finds every dev server and serves it at https://<name>.localhost, named by the project's .dcp.json or "dcp" config (default: its folder). Never hard-code ports. https://dcp.localhost shows what runs.
- First run on a machine: \`dcp service install\` (local HTTPS proxy from boot + trusted CA). \`dcp service status\` checks it.
- Running apps and every link: \`dcp ls --json\`; stop one: \`dcp stop <name|port> --yes\`. One URL for a webhook or callback (shared by default): \`dcp url <app> --tailscale\` or \`--cloudflare\`.
- Sharing online: \`dcp share --json\` (each provider, or the problem and its fix), \`dcp share --check\` (each link from the outside). Cloudflare setup, once: \`dcp share cloudflare on --zone <domain> --env-file .env\`.
- Docs: ${siteUrl}/llms-full.txt`;
