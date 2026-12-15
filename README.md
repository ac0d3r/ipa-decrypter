# ipa-decrypter

Yet another auto-ipa-decrypter tool (Powered by [ipatool](https://github.com/majd/ipatool) & [fairplay-decrypt](https://github.com/EthanArbuckle/fairplay-decrypt)).

Search apps by name or Bundle ID in the browser; the server downloads the encrypted IPA from the App Store via ipatool, then decrypts it locally using the account's FairPlay credential (`credential.bin`). It ships with a download queue, live progress, a local cache, user accounts (invite-code registration) and multiple App Store storefront accounts. UI inspired by [decrypt.34306.lol](https://decrypt.34306.lol/).

## Requirements

- Docker (recommended), or Go 1.27 + Bun to build from source
- A FairPlay `credential.bin` for each Apple ID (extracted once from a jailbroken device, see [fairplay-decrypt](https://github.com/EthanArbuckle/fairplay-decrypt))
- At least one Apple ID with access to the App Store

> Multiple accounts / storefronts are supported (the matching logged-in account is picked automatically per storefront), but only a single-account setup has been tested so far.

## Installation

```bash
# Option 1 — use the published image (a new one is pushed on every v* tag):
docker pull ghcr.io/ac0d3r/ipa-decrypter:latest
docker tag ghcr.io/ac0d3r/ipa-decrypter:latest ipa-decrypter:latest
docker compose up -d

# Option 2 — build the image locally, then run:
docker compose build
docker compose up -d
```

Once running:

- LAN: `http://<ip>:8080`
- Admin console: `http://<ip>:8080/admin` (default credentials `admin / admin`; change the password under "Users" after first login)

### FairPlay credential

Decryption needs the FairPlay `credential.bin` of the Apple ID that downloads the app. Extract it per [fairplay-decrypt](https://github.com/EthanArbuckle/fairplay-decrypt) and upload it in the admin console under "Accounts". Only logged-in accounts with a credential are used for decryption.

## Configuration

For Docker deployments, settings live in `.env` (see [.env.example](.env.example)):

| Variable | Default | Purpose |
|---|---|---|
| `HOST_PORT` | `8080` | Port exposed on the host |
| `DATA_DIR` | `./data` | Data directory (database, accounts, IPA files) — back this up and you're covered |
| `ADMIN_USERNAME` / `ADMIN_PASSWORD` | `admin` / `admin` | Admin account bootstrapped on first run |
| `KEYCHAIN_PASSPHRASE` | `ipatool-ipa-decrypter` | Passphrase for the ipatool keyring |

## Development

```bash
make deps        # install dependencies
make build-all   # build backend + frontend
make dev-web     # frontend dev server (proxies /api -> :8080)
make ci          # gofmt + go vet + go test
```

## Legal note

Use this project for research only, and only with apps you are licensed to. Use of the software and of your Apple ID remains your responsibility. The project is provided as-is, without warranty.

## License

[MIT](LICENSE)

## Credits

- [ipatool](https://github.com/majd/ipatool) — App Store authentication & IPA downloads
- [fairplay-decrypt](https://github.com/EthanArbuckle/fairplay-decrypt) — Offline FairPlay App Store IPA decryption with independent key derivation
- UI inspired by [decrypt.34306.lol](https://decrypt.34306.lol/)
