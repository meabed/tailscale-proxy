// What the site gives coding agents, in one place: the prompt the copy buttons copy, the section a repo keeps in its
// AGENTS.md, and the llms.txt intro (`scripts/gen-llms.ts` writes /llms.txt and /llms-full.txt from these and the pages).
import { siteUrl } from './pages';

export const llmsIntro = `tailscale-proxy (command: tsp) gives local dev servers real HTTPS addresses. On this machine: https://<name>.localhost for an app started with \`tsp run\`, with a certificate the OS trusts. Online: one stable URL per running dev server, through Tailscale (https://<machine>.<tailnet>.ts.net/<project>/, Funnel public or Serve tailnet only) and, when turned on, a Cloudflare Tunnel under your own domain (https://<app>-<machine>.<zone>), for webhooks, OAuth callbacks, phones and teammates. Open source, one Go binary, macOS, Linux, Windows.`;

export const agentPrompt = `You are working in a project whose dev servers run through tailscale-proxy (tsp). Use it instead of raw ports.

Check the machine first, and fix what is missing:
- \`tsp --version\` (missing: \`brew install meabed/tap/tsp\` or \`npm i -g tailscale-proxy\`)
- \`tsp doctor\` checks both halves and each sharing provider; each ✗ is followed by the command that fixes it, and it exits 1 when one fails.
- \`tsp service install\` fixes local HTTPS; it may ask the user for their password once, so tell them.
- Tailscale sign-in and Funnel are the user's to do in a browser; give them the link doctor prints.

Run an app at a local HTTPS name:
- Start the dev server the usual way (npm run dev, uvicorn, rails s, go run .): tsp finds it and serves it at https://<project folder>.localhost. Never hard-code a port.
- To pick the name, put it in the project: .tsp.json { "name": "<app>.<project>" }, or the "tsp" key of package.json / deno.json, [tool.tsp] in pyproject.toml, [package.metadata.tsp] in Cargo.toml, "extra"."tsp" in composer.json.
- \`tsp ls --json\` lists every app and link, one entry each (name, port, pid, source "found" or "run", dir, provider local/tailscale/cloudflare, url, state up/online/not shared/exited, public); https://tsp.localhost/api/status has them with requests and latency.
- A port is taken by a dev server left running: \`tsp stop <port>\` or \`tsp stop <name>\`, with --yes (there is no terminal to ask in) and --force when it ignores SIGTERM. Stop only servers you started, unless the user says so.
- To run a command through tsp instead (it picks a free port and sets $PORT and $HOST): \`tsp run <name> -- '<command using $PORT and $HOST>'\`, e.g. \`tsp run api.acme -- 'uvicorn main:app --port $PORT --host $HOST'\`.

Share an app online (webhooks, OAuth callbacks, a phone, a teammate):
- Sharing is on by default: the local HTTPS proxy keeps every dev server online through Tailscale (Funnel), after reboots too. \`tsp url <app> --tailscale\` (or \`--cloudflare\`) prints just that URL, e.g. \`curl $(tsp url api --cloudflare)/health\`; it exits 1 when the link is not online yet.
- \`tsp share --json\` says per provider whether it is on and online, and otherwise the problem, the fix and a docs link; \`tsp share --check\` opens every link from the outside (DNS, certificate, HTTP status). Run the fix it names, or hand it to the user when it is theirs (a sign-in, an admin page).
- Cloudflare (a public link under the user's own domain) is off until set up once: \`tsp share cloudflare on --zone <domain> --env-file <file with CLOUDFLARE_API_TOKEN>\`. The token needs Account › Cloudflare Tunnel › Edit and Zone › DNS › Edit; ask the user for it, never invent one.
- \`tsp share tailscale on --tailnet\` limits Tailscale to the tailnet (Serve); \`tsp share off\` turns every provider off. Change these only when the user asks.
- The URL is the same every time on this machine, so register it once with Stripe, GitHub, Slack or an OAuth provider.
- Apps see Host: localhost by default; use \`tsp --forward-host\` when the app builds absolute URLs (OAuth redirects).

Report the URLs you used. Docs for agents: ${siteUrl}/llms-full.txt`;

export const agentsMdSection = `## Local URLs (tailscale-proxy)

- Start apps as usual: tsp finds every dev server and serves it at https://<name>.localhost, named by the project's .tsp.json or "tsp" config (default: its folder). Never hard-code ports. https://tsp.localhost shows what runs.
- First run on a machine: \`tsp service install\` (local HTTPS proxy from boot + trusted CA). \`tsp service status\` checks it.
- Running apps and every link: \`tsp ls --json\`; stop one: \`tsp stop <name|port> --yes\`. One URL for a webhook or callback (shared by default): \`tsp url <app> --tailscale\` or \`--cloudflare\`.
- Sharing online: \`tsp share --json\` (each provider, or the problem and its fix), \`tsp share --check\` (each link from the outside). Cloudflare setup, once: \`tsp share cloudflare on --zone <domain> --env-file .env\`.
- Docs: ${siteUrl}/llms-full.txt`;
