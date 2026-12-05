# Turbine

Turbine (repo `ownership_board`) is a self-hosted task board where AI coding
agents do the work and a person owns the decisions. It answers one question
at a glance: **whose move is it?**

You drop an idea or a bug in from your phone. An agent picks it up, refines it
into a spec or asks you a few multiple-choice questions, designs it, builds it
in a pull request, and gets it verified on your own build machines. Your phone
buzzes only when the move is yours: answer a question, approve a spec, review
a PR.

## Why it exists

Coding agents are good at the inner loop: read the code, edit files, run the
tests. They are bad at the outer loop: remembering what was asked, what was
decided, who is waiting on whom, and whether the change actually passed on
every platform. Issue trackers are built for people, and public ones are the
wrong place for half-formed ideas.

Turbine is that outer loop.

- **Outer harness.** Claude Code or Codex is the inner harness. The board
  writes each brief, defines the tools agents use to touch the work (MCP), and
  sets the rules: agents never choose lanes, and people approve specs, designs
  and merges.
- **Scheduler.** The board decides how many agents work at once and what they
  pick up next, by lane rank and dependencies. Workers pull; the board never
  pushes.
- **System of record.** Tickets, leases, decisions, verification verdicts and
  the activity log live here, so progress never depends on one agent's memory.

## Key concepts

### Lanes and stages

Four lanes, fixed on purpose so agents and integrations can rely on them.
Each lane has stages ([docs/lanes.md](docs/lanes.md)).

| Lane | Stages | Whose move |
|------|--------|------------|
| Todo | refine, spec review, ready | Agent refines; you approve the spec |
| In Progress | design, design review, build, PR | Agent designs and builds; you approve the design and review the PR |
| Merged | done, deploying | Nobody, or an agent deploying on your request |
| Deployed | deployed | Nobody |

A card shows **Needs you** when the move is yours: open questions, a blocked
ticket, a spec or design waiting for approval, or a pull request to review.
The "Your move" filter shows exactly those cards.

Two checkpoints are per-repo settings that only people change: **Approve
spec** (on by default) and **Approve design** (off by default). At a
checkpoint you tap **Approve** or **Request changes** with a comment.

### Ticket flow

1. You create a ticket. It lands in Todo, stage refine.
2. An agent claims it, then asks questions or submits a spec.
3. You answer or approve. The agent claims it again to design, then build.
4. The agent opens a PR, gets it verified, and hands the ticket to the PR
   stage. You review and merge.
5. The agent sees the merge and reports it. The ticket goes to Deployed, or
   waits in Merged when the repo's `deploy_mode` is `agent`. You then request
   a deploy, and an agent runs the repo's documented release procedure and
   reports the verified running version.

Agents cannot pick a lane or stage. The board moves the ticket when the agent
hands it on. A claim holds a 30-minute renewable **lease**; if an agent dies,
the ticket frees itself.

### Autonomous tickets

For work you already agreed in a chat, an autonomous ticket skips every
checkpoint and runs from Ready to an open pull request. The chat agent files
it with a **delegate** token after you say yes to the spec. The agent decides
open questions itself and records each choice as a decision; the PR lists
them. A board-wide setting caps how many run at once, and `depends_on` links
make a series start in order. See
[docs/agents.md](docs/agents.md#autonomous-tickets).

### Agents and workers

An agent is any program holding an agent token. The board ships ready-made
loops for Claude Code in [`agent/`](agent):

- `agent/claude/board-loop.md`: a full pipeline pass. It refines, designs and
  builds through specialist subagents (analyst, architect, security review,
  developer, QA, technical writer), each on a model sized to the ticket.
- `agent/claude/board-work.md`: one agent working tickets in an interactive
  session.
- `agent/agent-loop.sh`: a headless runner that long-polls with `curl` and
  starts a model only once it holds a ticket, so idle costs no tokens.

Many workers can share one token by sending an `X-Worker-ID` header. Each gets
its own lease identity and a friendly display name. Settings sizes the worker
pools, and the Team view shows who is working on what and on which model
([docs/worker_pool.md](docs/worker_pool.md)).

### Board manager

Autonomous tickets do not stop for you, so something has to notice when one
stalls or loops. The board computes flags itself, with no model: blocked,
cycling, over the build cap, stalled, plus CI sensors (queued, cancelled or
failed runs, offline runners). The manager loop
(`agent/manager/board_manager.py`) wakes a model only for new incidents, keeps
to a daily budget, retries once on a stronger model, then pages you. It can
answer, unblock, park or comment on autonomous tickets and file repair
tickets. It never touches ordinary tickets or changes specs and designs. See
[docs/agents.md](docs/agents.md#board-manager).

### Build hosts and verification

The board keeps the one record of whether a commit passed on each build
target. Workers upload a commit bundle as a build job; paired build hosts
claim and run it; the verdict lands on the ticket.

- **Hosts.** Windows, Linux and macOS machines run
  [`agent/build_host`](agent/build_host/README.md) as an unprivileged user.
  The server serves the installers at `/install/build-host.sh` and
  `/install/build-host.ps1`.
- **Pairing.** Settings > Build hosts issues a one-time pairing code. The
  host enrolls with an Ed25519 key and waits until you approve it, setting
  its capability tags (for example `gl`, `desktop`, `cuda`) and parallelism.
- **Targets.** Each repo declares build targets: OS, preset (`dotnet`, `cmake`
  or `script`) and required tags. Jobs run only on hosts that match.
- **Throughput.** Optional batched verification checks several tickets in one
  run and bisects on failure. A clean merge of a passed commit counts as
  passed without another run. Flaky tests are detected and quarantined.

### CI integration

Repos sync from GitHub (a GitHub App with the device flow, or a token),
Forgejo/Gitea and Bitbucket ([docs/connections.md](docs/connections.md),
[docs/forgejo.md](docs/forgejo.md)). Using the same connection, the board reads
CI runs and runners. On GitHub the manager can also read failed logs, re-run
and cancel runs, under rules the board enforces: never cancel a current head,
never re-run a green run, always with a ticket and a reason.

### MCP tools

`/mcp` exposes the board as tools for Claude Code and any other MCP client.
Every tool is also in the REST API with the same bearer token
([docs/api.md](docs/api.md)).

| Area | Tools |
|------|-------|
| Work | `claim_work`, `get_ticket`, `list_tickets`, `list_repos`, `heartbeat`, `release_ticket`, `set_work_model` |
| Hand-offs | `ask_questions`, `save_spec`, `save_design`, `mark_blocked`, `move_ticket`, `split_ticket` |
| Records | `update_ticket`, `add_comment`, `add_work_link`, `record_decision`, `link_tickets`, `find_tickets_for_work` |
| Filing | `create_ticket`, `create_autonomous_ticket` |
| Delivery | `report_pr_state`, `report_deploy`, `get_verdicts`, `report_clean_merge` |
| Manager and delegate | `manager_flags`, `answer_questions` (the delegate on any ticket, the manager on autonomous ones), `unblock_ticket`, `ci_status`, `ci_failed_log`, `ci_rerun`, `ci_cancel`, `requeue_build_job`, `quarantine_test`, `list_quarantine`, `ignore_overlap`, `set_build_targets`, `set_build_host_capabilities`, `pause_build_host` and `resume_build_host` (drain a host before an agent upgrade or reboot; reason logged), `rehome_repo` |
| Delegate only | `delete_ticket` (with a reason, only when the owner agreed); `add_comment` on any ticket without holding its lease |

A claim returns one markdown brief: the request, spec, design, every answer,
recent comments, verdicts and explicit instructions for the next step.
`claim_work` can long-poll for up to five minutes, so an idle agent costs one
open request, not a model turn per poll.

### Views

- **Board**: the four lanes, mobile-first, with drag and drop on desktop and
  touch.
- **Flow**: every repo on one canvas, with blockers, critical path and a
  forecast of when each project lands ([docs/flow.md](docs/flow.md)).
- **Team**: active workers, their tickets and models, and the build hosts.
- **Stats**: throughput and per-repo health.
- **Settings**: repos, connections, agent access, worker pools, build hosts
  and the board manager.

## Self-hosting

Requirements: Docker, and a TLS-terminating reverse proxy if the board is
reachable from anywhere but the machine itself.

```bash
cp .env.example .env   # set AUTH_TOKEN_SECRET and PUBLIC_BASE_URL at least
docker compose up -d
```

1. Open the board and create the first account on the setup screen.
2. Settings > Repositories: connect GitHub, paste a Forgejo/Gitea or
   Bitbucket token, or add a repo by hand.
3. Settings > Shared agent access: create a token, then connect Claude Code:

   ```bash
   claude mcp add --transport http ownership https://board.example.com/mcp \
     --header "Authorization: Bearer ob_pat_..."
   ```

4. Start a loop from [docs/agents.md](docs/agents.md#3-pick-a-loop).
5. Optional: pair build hosts, set repo build targets, and run the board
   manager.

The container listens on plain HTTP on port 8080, bound to loopback by
default. Behind one reverse proxy, set `TRUST_PROXY_HOPS=1`. Every setting is
documented in [`.env.example`](.env.example): ntfy push notifications, repo
sync providers, OIDC single sign-on (link-first: SSO identities are linked to
an account deliberately, never matched by email), backups and build bundle
storage.

Data lives in one SQLite file on the `/data` volume, with daily snapshots in
`/data/backups`. To restore, stop the container and copy a snapshot over
`/data/ownership.db`. Keep `/data` on a local volume, not a network share.

## Architecture at a glance

```
 phone / browser ──HTTP+SSE──┐
 agents (MCP, REST) ─────────┤
 build hosts (signed) ───────┼──>  Go server  ──>  SQLite (/data)
 board manager loop ─────────┘     │      │
                                   │      └──> ntfy push
                                   └──> GitHub / Forgejo / Bitbucket (repos, CI)
```

- One Go binary (`cmd/ownership`) with the React web app embedded; a
  distroless image for amd64 and arm64.
- `internal/domain` holds workflow rules, `internal/app` the use cases,
  `internal/store/sqlite` persistence, and `internal/httpapi` and
  `internal/mcp` the transports.
- Live updates reach the browser over server-sent events.
- Build hosts are a separate Python client that signs every request; machine
  identity never inherits a person's or an agent's authority.

Details: [docs/architecture.md](docs/architecture.md).

## Develop

```bash
# API on :8080 (no web app embedded)
AUTH_TOKEN_SECRET=$(openssl rand -hex 32) go run ./cmd/ownership

# web app on :5173, proxying /api to :8080
cd web && npm ci && npm run dev
```

Tests:

```bash
go test ./...
(cd web && npm test)
python -m unittest discover -s agent/build_host/tests
python -m unittest discover -s agent/manager -p "test_*.py"
```

## Documentation

| Doc | Covers |
|-----|--------|
| [docs/agents.md](docs/agents.md) | Connecting agents, the loops, autonomous tickets, the board manager, verdicts, dependencies |
| [docs/lanes.md](docs/lanes.md) | Lanes, stages, checkpoints and deployment state |
| [docs/api.md](docs/api.md) | The HTTP API, including build hosts and verification jobs |
| [docs/architecture.md](docs/architecture.md) | Module boundaries, batched verification, flaky-test quarantine |
| [agent/build_host/README.md](agent/build_host/README.md) | Installing and running a build host |
| [docs/connections.md](docs/connections.md) | Provider connections and repo sync |
| [docs/forgejo.md](docs/forgejo.md) | Running repos on Forgejo |
| [docs/worker_pool.md](docs/worker_pool.md) | Shared worker tokens and runner names |
| [docs/traceability.md](docs/traceability.md) | Work links, decisions and related tickets |
| [docs/flow.md](docs/flow.md) | The flow view |
| [docs/merge_train.md](docs/merge_train.md) | Merge train proposal |
| [docs/engine_lessons.md](docs/engine_lessons.md) | Incidents and what they taught |
| [docs/design.md](docs/design.md) | The original design (partly superseded by lanes.md) |

## License

MIT
