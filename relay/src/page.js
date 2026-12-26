// The page people see when they open an invite link in a browser. It tells them
// how to join from a computer, and tells people on a phone that they need one.
//
// The link's secret sits after the #, which browsers do not send to servers.
// The small script below reads it only to show the full join command, and to
// copy or share it when the visitor asks. The Content-Security-Policy blocks
// every kind of network request from the page, so the secret has no way out.
//
// Without JavaScript, both install commands show and the join command has a
// placeholder where the link goes.

const HTML = (nonce) => `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Join a lanchat room</title>
<style nonce="${nonce}">
  :root { color-scheme: light dark; --line: #8886; --soft: #8882; }
  * { box-sizing: border-box; }
  [hidden] { display: none !important; }
  body { font: 16px/1.6 ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; max-width: 46rem; margin: 0 auto; padding: clamp(1.5rem, 8vh, 6rem) 1.25rem 3rem; }
  h1 { font-size: 1.4rem; line-height: 1.3; margin: 0 0 .5rem; }
  h2 { font-size: 1rem; margin: 2.25rem 0 .5rem; }
  p { margin: .5rem 0; }
  a { color: inherit; }
  button { font: inherit; color: inherit; cursor: pointer; background: var(--soft); border: 1px solid var(--line); border-radius: 6px; padding: .6rem 1rem; }
  button:hover { background: var(--line); }
  :focus-visible { outline: 2px solid; outline-offset: 2px; }
  .cmd { display: flex; border: 1px solid var(--line); border-radius: 6px; background: var(--soft); margin: .5rem 0 1rem; }
  .cmd code { flex: 1; min-width: 0; padding: .75rem 1rem; font: inherit; overflow-wrap: anywhere; }
  .cmd button { flex: none; width: 7.5rem; border-width: 0 0 0 1px; border-radius: 0 5px 5px 0; }
  .box { border: 1px solid var(--line); border-radius: 6px; padding: 1rem; margin: 1.5rem 0; }
  .box p { margin: 0 0 1rem; }
  .box button { margin: 0 .5rem .5rem 0; }
  .soft { font-size: .875rem; opacity: .8; }
  @media (max-width: 34rem) {
    .cmd { flex-direction: column; }
    .cmd button { width: auto; border-width: 1px 0 0; border-radius: 0 0 5px 5px; }
  }
</style>
</head>
<body>
<main>
<h1>You're invited to a lanchat room</h1>
<p>lanchat is an encrypted chat that runs in a computer's terminal. Nothing is saved. <a href="https://github.com/granthgg/sshhh-lanchat" target="_blank" rel="noopener noreferrer">What is it?</a></p>

<div class="box" id="bad" role="alert" hidden>This link is incomplete. Ask for it again and copy all of it, including everything after the #.</div>

<div class="box" id="phone" hidden>
<p><strong>You'll need a computer.</strong> lanchat doesn't run on phones or tablets yet. Send the link to yourself, then open it on a Mac, Windows or Linux computer.</p>
<button id="send" type="button">Copy the link</button><button id="anyway" type="button">Show the steps</button>
</div>

<div id="steps">
<h2>1. Install lanchat, or update it</h2>
<div id="unix">
<p>On macOS or Linux, open the Terminal app, paste this and press Enter:</p>
<div class="cmd"><code>curl -fsSL https://raw.githubusercontent.com/granthgg/sshhh-lanchat/main/scripts/get.sh | sh</code></div>
</div>
<div id="windows">
<p>On Windows, open PowerShell from the Start menu, paste this and press Enter:</p>
<div class="cmd"><code>irm https://raw.githubusercontent.com/granthgg/sshhh-lanchat/main/scripts/get.ps1 | iex</code></div>
</div>
<button id="other" type="button" hidden>Using a different computer?</button>

<h2>2. Join the room</h2>
<p>Paste this in the same window and press Enter:</p>
<div class="cmd"><code id="join">lanchat join "&lt;paste the full link here&gt;"</code></div>
<p class="soft">If the command isn't found, open a new window and paste it there.</p>
</div>

<p class="soft">Anyone with this link can read the room, so share it privately. The part after the # is the key. Your browser keeps it on this page and does not send it to the relay.</p>
</main>

<script nonce="${nonce}">
  const $ = (id) => document.getElementById(id);

  const copy = async (button, text) => {
    const label = button.textContent;
    try {
      await navigator.clipboard.writeText(text);
      button.textContent = "Copied";
    } catch {
      button.textContent = "Can't copy";
    }
    button.disabled = true; // so a second click can't save "Copied" as the label
    setTimeout(() => { button.textContent = label; button.disabled = false; }, 1500);
  };

  for (const code of document.querySelectorAll(".cmd code")) {
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = "Copy";
    button.onclick = () => copy(button, code.textContent);
    if (code.id === "join") button.id = "copy-join";
    code.after(button);
  }

  const agent = navigator.userAgent;
  // An iPad calls itself a Mac, but no Mac has a touch screen.
  const phone = /Android|iPhone|iPad|Mobile/.test(agent) || (/Mac/.test(agent) && navigator.maxTouchPoints > 1);
  if (phone) {
    $("steps").hidden = true;
    $("anyway").onclick = () => { $("steps").hidden = false; $("anyway").hidden = true; };
    if (navigator.share) $("send").textContent = "Send the link";
    $("send").onclick = () => {
      if (!navigator.share) return copy($("send"), location.href);
      navigator.share({ url: location.href }).catch(() => {}); // closing the share sheet is not a problem
    };
  } else {
    const other = $(/Windows/.test(agent) ? "unix" : "windows");
    other.hidden = true;
    $("other").hidden = false;
    $("other").onclick = () => { other.hidden = false; $("other").hidden = true; };
  }

  const show = () => {
    const ok = /^#[A-Za-z0-9_-]{22}$/.test(location.hash);
    const bad = !ok && location.hash !== "";
    $("bad").hidden = !bad;
    $("phone").hidden = !phone || bad; // one problem at a time
    $("send").hidden = $("copy-join").hidden = !ok;
    $("join").textContent = 'lanchat join "' + (ok ? location.origin + "/" + location.hash : "<paste the full link here>") + '"';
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
      "Cross-Origin-Opener-Policy": "same-origin",
      "Referrer-Policy": "no-referrer",
      "X-Content-Type-Options": "nosniff",
      "X-Robots-Tag": "noindex",
      "Cache-Control": "no-store",
    },
  });
}
