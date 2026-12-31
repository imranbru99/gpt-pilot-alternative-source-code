<div align="center">

<img src="web/static/icon.svg" width="84" alt="Cairn">

<h1>Cairn: GPT Pilot alternative in Go</h1>

**Small steps, each one marked.** A self-hosted logbook and co-pilot for building software step by step: an aim, a patch you accept place by place, a check, and a way back.

[Quick start](#quick-start) · [The companion](#the-companion) · [API](#api) · [Contact](#contact)

![A project in Cairn with the next thing to do, the open step and the steps so far](docs/screenshots/project.jpg)

</div>

GPT Pilot became known for building an application together with a developer, one step at a time. Cairn takes that idea and puts the step in the centre. You plan small steps, look at every proposed change, run the check on your own computer, and write down what a fault was not before you find what it was. A language model can propose. It never decides, and everything else works without one.

## What it does

- **One step at a time.** Aim, way of checking, ceilings for time and cost. A step is done when every place is decided, a check passed on exactly these files, no trail is open and, if you like, a second person has looked.
- **Yes or no for every place.** Patches from people, scripts or a model are shown by file and by place. If a file changed in the meantime, you see what stands there now. Nothing is merged by guessing.
- **Checks on your computer.** The server never runs project code. It can only ask for a check by name. The companion looks the name up in your own file and starts nothing before you typed yes.
- **Errors read by rules.** File, line, message and the usual cause, for Go, Python, JavaScript, Java and common compilers. Add what your team has learned as known causes.
- **Debugging trails.** Observation, suspicion, experiment, result. An experiment that was made is refused the second time, with what came out of it.
- **Back to any state.** Every accepted place makes a state of all files. Go back byte for byte, and forward again.
- **Where were we?** Pause with a sentence. Whoever comes back sees it first, with the open step, what is missing and what others did.
- **Secrets stay at home.** Key files are never sent, output is masked on your computer and again on the server, and a model sees only released files.
- **Time and cost for each step**, session reports as Markdown, every state as ZIP, every difference as a patch that git reads.

## Screenshots

| A patch, place by place | A debugging trail |
| --- | --- |
| ![A patch with a place that does not fit any more](docs/screenshots/patch.jpg) | ![A trail with a suspicion that was ruled out](docs/screenshots/trail.jpg) |
| **The open step** | **What the model may see** |
| ![A step with aim, patches and checks](docs/screenshots/step.jpg) | ![Released files and requests](docs/screenshots/model.jpg) |
| **All states** | **Files and companions** |
| ![The states of a project](docs/screenshots/states.jpg) | ![Files of a project](docs/screenshots/files.jpg) |
| **Home page** | **Where were we?** |
| ![The public home page](docs/screenshots/home.jpg) | ![The overview after signing in](docs/screenshots/desk.jpg) |
| **Billing** | **Administration** |
| ![Plans and invoices](docs/screenshots/billing.jpg) | ![The administration of the platform](docs/screenshots/admin.jpg) |

## The companion

One small program on the computer of the developer, built from this repository. Start the demo first (see [Quick start](#quick-start)), sign in as `editor@demo.test`, make a new project, open **Files** and make a key. Then:

```bash
go build -o cairn ./cmd/cairn
mkdir -p /tmp/hello && echo "hello" > /tmp/hello/hello.txt
./cairn -C /tmp/hello connect http://127.0.0.1:8080
./cairn -C /tmp/hello send -m "First files"
echo "same: grep -q hello hello.txt" >> /tmp/hello/.cairn/checks
./cairn -C /tmp/hello status
./cairn -C /tmp/hello watch
```

`connect` asks for the key. `watch` waits: plan a step in the browser, open it, ask for the check `same`, and answer in the terminal.

| Command | What it does |
| --- | --- |
| `cairn status` | Compares the folder with the project |
| `cairn send` | Makes the files of the folder the present state |
| `cairn pull` | Brings accepted changes. A file changed on both sides stops it before anything is written |
| `cairn propose "Title"` | Makes a patch out of your changes, for the open step |
| `cairn watch` | Waits for checks and asks you before each one |

The allowed commands stand in `.cairn/checks`. They run without a shell, with a time limit, and the output is masked before it is sent. If the connection breaks, the result is sent later and the command is not run again.

## API

Make a key as `manager@demo.test` under **API keys**. The first call plans a step in the demo project, the second reads an error:

```bash
export KEY=sk_...
curl -X POST http://127.0.0.1:8080/api/v1/projects/3/steps \
  -H "Authorization: Bearer $KEY" \
  -d '{"title":"Show the weather","proof":"Look at the board on a windy day"}'
curl -X POST http://127.0.0.1:8080/api/v1/read \
  -H "Authorization: Bearer $KEY" \
  -d '{"output":"--- FAIL: TestNext (0.00s)\n    table_test.go:23: got 14:10, want 14:40"}'
```

Patches can be proposed in the same way, and then wait for a person. Accepting, reviewing and finishing are not part of the API on purpose. All addresses are on the page **Docs** of your installation.

## Business features in every workspace

| Area | What is included |
| --- | --- |
| Public site | Home, features, pricing, about, FAQ, blog, contact, status, API docs, terms, privacy, sitemap |
| Accounts | Sign-up, sign-in, password reset, device list, rate limits |
| Teams | Several workspaces per user, email invitations, seat limits |
| Billing | Plans with enforced limits, invoices, manual payment approval, Stripe Checkout with signed webhooks |
| Support | Ticket threads between customers and staff |
| API | REST API, scoped keys (read-only or read and write), 120 requests a minute per key |
| Data | Search, filters and CSV export in every module |
| Administration | Users, workspaces, invoices, support desk, messages, blog, email log, audit log, settings |
| Live updates | Notifications over server-sent events |

## Roles

| Role | Access |
| --- | --- |
| Owner | Everything in the workspace, including payments and private projects |
| Manager | Team, API keys, model connection, activity log, rules and people of every project they can see |
| Editor | Plan steps, propose and accept patches, ask for checks, review, connect a companion; rules of the projects they lead |
| Viewer | Read projects, take files and reports, use the error reader |
| Support (platform) | Users and workspaces (read), tickets, contact messages |
| Administrator (platform) | The whole installation |

## Quick start

You need Go 1.27 or newer, or Docker.

```bash
git clone https://github.com/imranbru99/gpt-pilot-alternative-source-code.git
cd gpt-pilot-alternative-source-code
go run . -demo
```

Open http://127.0.0.1:8080 and sign in with `owner@demo.test` and `demo-pass-2026`. The same password works for `admin@`, `support@`, `manager@`, `editor@` and `viewer@demo.test`. The `-demo` flag is for local testing only.

### Production

```bash
cp .env.example .env
# set BASE_URL, ADMIN_EMAIL and ADMIN_PASSWORD in .env
docker compose up -d --build
```

Put a reverse proxy with HTTPS in front of port 8080 and set `TRUST_PROXY=true` in `.env`, so that limits count each visitor and not the proxy. The proxy has to add the visitor's address to `X-Forwarded-For`, and port 8080 should be reachable only through it. Back up the `data` volume: it holds the database and the encryption key.

## Connecting a language model

Cairn works without a model. With one, people can ask for steps, for a patch and for suspicions. The answer is always a proposal: a person takes it over or puts it away. The model sees the words of the project and the files you released, nothing else. A file with something that looks like a secret is held back, and each request can be read afterwards exactly as it was sent.

Set it for the whole server with `LLM_BASE_URL`, `LLM_API_KEY` and `LLM_MODEL`, or per workspace under **Settings**. Keys are stored encrypted with AES-GCM.

To let workspaces use a model on a private address, set `ALLOW_PRIVATE_NETWORK=true`. It is off by default so that users cannot reach your internal network.

## Technology

- Go with the standard library HTTP server, router and templates
- SQLite in WAL mode through a pure Go driver, so there is no CGO and no separate database
- Server-rendered pages with a small amount of plain JavaScript, no front-end build step
- One binary with every template and asset embedded
- PBKDF2 password hashing, cross-origin request protection, content security policy, private-address blocking for outgoing requests

```
main.go              start-up and shutdown
internal/platform    accounts, roles, billing, support, administration, module engine
internal/agent       model client and network safety
internal/app         projects, steps, patches, checks, trails, reports
internal/patch       comparing, applying and reading patches
internal/source      file names, archives, secrets, control characters
internal/trace       reading error output
internal/companion   the program on the developer's computer
cmd/cairn            its command line
web                  templates, styles, scripts
```

Run the checks with `go vet ./... && go test ./...`.

## Known limits

- Error output is read by rules for Go, Python, JavaScript, Java and common compilers. Other output is kept as text without a reading.
- Secrets are found by their form and, on your own computer, by the values in the environment and in `.env` files. A password without any mark can slip through. Look at an output before you share it.
- A project holds up to 4,000 files, 2 MB for each and 48 MB in all. A ZIP in the browser may have 5 MB.
- The companion asks before every check, and then the command runs with your own rights. It is not a sandbox.
- The companion was tested on Linux. It is compiled for macOS and Windows in the release checks, but was not run there. On Windows a check that is stopped may leave programs behind that it started.
- The model is asked through any OpenAI-compatible service. The release checks use a stand-in, not a paid service.
- One server process per database. SQLite suits small and medium teams, not multi-server clusters.
- Paid plans last one month and are renewed by a new payment. There is no automatic card renewal.
- The Docker files are provided as a starting point and were not run in the release checks.
- Stripe and email need your own accounts and keys. Test them with your credentials before launch.
- The terms and privacy pages are templates and need legal review.

## License

[MIT](LICENSE)

Independent project. Not affiliated with, endorsed by or derived from the code of GPT Pilot or its makers. The name is used only to describe what this software is an alternative to.

## Contact

Built and maintained by **Imran Ahmed**. For custom development, installation, integrations or a tailored version of this project:

- Contact: https://imrandev.bd/contact
- Website: https://imrandev.bd
- GitHub: https://github.com/imranbru99
