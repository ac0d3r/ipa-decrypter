# ipa-decrypter

Yet another auto-ipa-decrypter tool: search apps by name or Bundle ID in the browser, and the server downloads the encrypted IPA from the App Store and decrypts it locally. It ships with a download queue, live progress, a local cache, user accounts (invite-code registration) and multiple App Store storefront accounts.

## Requirements

- Docker (recommended), or Go 1.27 + Bun to build from source
- At least one Apple ID with access to the App Store, and its FairPlay `credential.bin` (see [FairPlay credential](#fairplay-credential))

## Installation

```bash
# Option 1 — use the published image:
docker compose pull
docker compose up -d

# Option 2 — build the image locally:
docker compose build
docker compose up -d
```

Once running:

- LAN: `http://<ip>:8080`
- Admin console: `http://<ip>:8080/admin`, default credentials `admin / admin`. Change the password under "Users" after first login: `ADMIN_USERNAME` / `ADMIN_PASSWORD` only take effect when no admin exists yet.

### FairPlay credential

Decryption needs the FairPlay `credential.bin` of the Apple ID that downloads the app. Extract it once from a jailbroken device per [fairplay-decrypt](https://github.com/EthanArbuckle/fairplay-decrypt), then upload it in the admin console under "Accounts".

Each download picks a logged-in account with a credential for the requested storefront. Multiple accounts / storefronts are supported, but only a single-account setup has been tested so far.

## Configuration

Settings are environment variables; Docker deployments set them in `.env` (see [.env.example](.env.example)):

| Variable | Default | Purpose |
|---|---|---|
| `HOST_PORT` | `8080` | Port exposed on the host (Docker only) |
| `DATA_DIR` | `./data` | Data directory (database, accounts, IPA files); back it up to keep everything |
| `ADMIN_USERNAME` / `ADMIN_PASSWORD` | `admin` / `admin` | Admin account created on first run |
| `KEYCHAIN_PASSPHRASE` | `ipatool-ipa-decrypter` | Passphrase for the ipatool keyring |
| `MAX_CONCURRENT_TASKS` | `1` | Tasks downloaded/decrypted at once; the rest wait in the queue |

When running from source, these may also need adjusting (the Docker image sets them):

| Variable | Default | Purpose |
|---|---|---|
| `LISTEN_ADDR` | `:8080` | HTTP listen address |
| `WEB_DIR` | `./web/dist` | Built frontend |
| `IPATOOL_BIN` | `ipatool` | ipatool binary |

## Development

```bash
make deps        # install dependencies
make build-all   # build backend + frontend
make dev-web     # frontend dev server (proxies /api -> :8080)
make fmt         # format Go + web sources
make lint        # golangci-lint + ESLint/Prettier
make ci          # the checks CI runs
```

## Legal note

Use this project for research only, and only with apps you are licensed to. Use of the software and of your Apple ID remains your responsibility. The project is provided as-is, without warranty.

## License

[MIT](LICENSE)

## Credits

- [ipatool](https://github.com/majd/ipatool) — App Store authentication & IPA downloads
- [fairplay-decrypt](https://github.com/EthanArbuckle/fairplay-decrypt) — Offline FairPlay App Store IPA decryption with independent key derivation
- UI inspired by [decrypt.34306.lol](https://decrypt.34306.lol/)
