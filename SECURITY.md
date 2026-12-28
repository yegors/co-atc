# Security

## What to expect

co-atc is made for a trusted local network. By design there is **no login and no access control**: anyone who can reach it can

- listen, retune radios, and change all settings
- read the antenna position, which is often a home address
- use transcription and the assistant at the cost of the saved API key (the key itself is never returned)
- fill the disk with recordings, up to the set limit

So:

- Do not forward its ports (8000, 8443, 30005 and the rtl_tcp ports from 1234) or put it on a public server.
- For access from outside, use a VPN such as WireGuard, or a reverse proxy with authentication in front of the web port.
- To keep it on one computer, start it with `-listen 127.0.0.1:8000 -listen-tls ""`, set the Beast port to 0 under **Setup**, and block the rtl_tcp ports in the firewall.
- Protect `data/`: the database holds API keys in plain text.

## Report a vulnerability

Please do not describe it in a public issue. Use **Report a vulnerability** under the repository's [Security tab](https://github.com/yegors/co-atc/security). If that is not available, open an issue that only asks for a private contact.

Of interest is anything beyond the list above: for example running code through a radio signal or an API request, reading files outside `data/`, getting an API key out, or attacks through a web page that a user of co-atc visits.

Only the latest version on `main` receives fixes.
