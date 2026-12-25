// The page people see when they open an invite link in a browser. It tells them
// what to type in a terminal.
//
// The link's secret sits after the #, which browsers do not send to servers.
// The small script below reads it only to print the full join command on
// screen. The Content-Security-Policy blocks every kind of network request
// from the page, so the secret has no way out of the browser.

const HTML = (nonce) => `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Join a lanchat room</title>
<style nonce="${nonce}">
  :root { color-scheme: light dark; --line: #8884; --soft: #8882; }
  body { font: 16px/1.6 ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; max-width: 44rem; margin: 12vh auto; padding: 0 1.25rem; }
  h1 { font-size: 1.35rem; margin: 0 0 .5rem; }
  h2 { font-size: 1rem; margin: 2rem 0 .5rem; }
  pre { background: var(--soft); border: 1px solid var(--line); border-radius: 6px; padding: .8rem 1rem; white-space: pre-wrap; overflow-wrap: anywhere; margin: .4rem 0; }
  button { font: inherit; padding: .35rem .9rem; border: 1px solid var(--line); border-radius: 6px; background: var(--soft); color: inherit; cursor: pointer; }
  p.small { font-size: .85rem; opacity: .75; }
</style>
</head>
<body>
<h1>You're invited to a lanchat room</h1>
<p>lanchat is an encrypted chat that runs in your terminal. Nothing is saved.</p>

<h2>1. Install lanchat, or update it</h2>
<p>macOS or Linux:</p>
<pre>curl -fsSL https://raw.githubusercontent.com/granthgg/sshhh-lanchat/main/scripts/get.sh | sh</pre>
<p>Windows (PowerShell):</p>
<pre>irm https://raw.githubusercontent.com/granthgg/sshhh-lanchat/main/scripts/get.ps1 | iex</pre>

<h2>2. Join the room</h2>
<pre id="cmd">lanchat join "&lt;paste the full link here&gt;"</pre>
<button id="copy" type="button" hidden>Copy command</button>
<p id="bad" hidden>This link is incomplete. Ask for it again and copy all of it, including everything after the #.</p>

<p class="small">Anyone with this link can read the room, so share it privately. The part after the # is the key. Your browser keeps it on this page and does not send it to the relay.</p>

<script nonce="${nonce}">
  const show = () => {
    const ok = /^#[A-Za-z0-9_-]{22}$/.test(location.hash);
    const copy = document.getElementById("copy");
    copy.hidden = !ok;
    document.getElementById("bad").hidden = ok || location.hash === "";
    if (!ok) return;
    const command = 'lanchat join "' + location.origin + "/" + location.hash + '"';
    document.getElementById("cmd").textContent = command;
    copy.onclick = async () => {
      await navigator.clipboard.writeText(command);
      copy.textContent = "Copied";
    };
  };
  addEventListener("hashchange", show);
  show();
</script>
</body>
</html>
`;

export function landingPage() {
  const nonce = crypto.randomUUID();
  return new Response(HTML(nonce), {
    headers: {
      "Content-Type": "text/html; charset=utf-8",
      "Content-Security-Policy":
        `default-src 'none'; script-src 'nonce-${nonce}'; style-src 'nonce-${nonce}'; ` +
        "base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
      "Referrer-Policy": "no-referrer",
      "X-Content-Type-Options": "nosniff",
      "X-Robots-Tag": "noindex",
      "Cache-Control": "no-store",
    },
  });
}
