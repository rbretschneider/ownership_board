# Connect GitHub (one-time setup)

The board lists your repos through a GitHub App that can only read repository
metadata (names, descriptions, default branches). It cannot read code or write
anything. You register the App once; after that Settings > Repositories has a
**Connect GitHub** button that works like signing in to GitHub Desktop.

1. On GitHub: **Settings → Developer settings → GitHub Apps → New GitHub App**.
2. **GitHub App name:** anything unique, such as `ownership-board-<you>`.
   **Homepage URL:** your board's address (any URL works).
3. **Identifying and authorizing users:** leave *Callback URL* empty, keep
   **Expire user authorization tokens** ticked, leave *Request user
   authorization during installation* unticked, and tick **Enable Device Flow**.
4. **Webhook:** untick *Active*.
5. **Permissions:** under *Repository permissions*, leave **Metadata: Read-only**
   (the default) and add nothing else. No account or organization permissions.
6. **Where can this GitHub App be installed?** *Only on this account*. Choose
   *Any account* only if you need to install it on an organization; that lets
   other accounts install your app, which grants them nothing on your board.
7. **Create GitHub App**, then copy the **Client ID** (it starts with `Iv`).
   You do not need a client secret or a private key.
8. **Install App** (left menu) → your account → **All repositories**, so
   repos you create later are included automatically. Repeat for each
   organization whose repos you want.
9. Put `GITHUB_APP_CLIENT_ID=<the Client ID>` in the board's `.env` and
   restart it. Open Settings > Repositories > **Connect GitHub**, enter the
   code at github.com/login/device, and confirm the account the board shows.

The board refreshes its token by itself (tokens last 8 hours, renewal lasts 6
months) and re-syncs every hour. Disconnect in Settings forgets the board's
copy; to revoke the grant on GitHub too, remove the app under **GitHub →
Settings → Applications → Authorized GitHub Apps**.

Forgejo/Gitea and Bitbucket have a token form under **Add another provider**.
Use a Forgejo token with `read:user` and `read:repository` only, or a Bitbucket
scoped API token with `read:repository:bitbucket` and `read:user:bitbucket`.

# Running an agent

An agent is any program holding an agent token. It claims a ticket, reads the
brief, does the work, and reports back. This page sets that up for Claude
Code, but nothing in the board is specific to one agent.

## 1. Create a token

Settings > Agent tokens > New token. Name it after the agent (the name is
what the timeline shows and what holds leases), and copy the secret: it is
shown once.

## 2. Connect Claude Code to the board

```bash
claude mcp add --transport http ownership https://board.example.com/mcp \
  --header "Authorization: Bearer ob_pat_..."
```

The MCP server offers these tools:

| Tool | Does |
|------|------|
| `claim_work` | Claims the next ticket and returns its brief. `repo` limits it to one repo; `wait_seconds` (up to 300) blocks until work appears. It never returns a ticket that is waiting on an unmerged dependency (see [Dependencies](#dependencies)). |
| `get_ticket` | Reads a brief without claiming. |
| `list_repos` | Lists repos with their ids, to work out where a ticket belongs. |
| `ask_questions` | Posts a round of questions. The ticket keeps its lane and stage, the human is notified, and your lease ends. The ticket is claimable again once every question is answered. |
| `save_spec` | Saves the refined spec while refining. With `submit: true` the ticket goes to the owner for approval (or straight to Ready when the repo has Approve spec off) and your lease ends. A submit needs a repo on the ticket. |
| `save_design` | Saves the design while designing. With `submit: true` the ticket goes to the owner for approval (or straight to build when the repo has Approve design off) and your lease ends. |
| `mark_blocked` | Stops work when you cannot go on and no question would help. Takes a short reason. The owner is notified, your lease ends, and nobody claims the ticket until a person unblocks it. |
| `update_ticket` | Sets `repo_id`, `pr_url`, `branch` or `title`. `title` and `repo_id` only while refining; `pr_url` and `branch` only while building. |
| `move_ticket` | Submits a finished build to stage `pr` with `lane: "in_progress"`, keeping it in In Progress. Needs `pr_url` set, no open questions and no block. This stage handoff ends your lease. Deprecated agent input `lane: "review"` remains an alias; Review is not a list filter or human drop target. |
| `add_comment` | Adds a comment. |
| `heartbeat` / `release_ticket` | Keeps or gives up the lease. |
| `create_ticket` | Files a follow-up story or bug, optionally already linked (`relation` + `related_ticket_id`). `depends_on: [ids]` lists tickets in the same repo it waits for. |
| `create_autonomous_ticket` | Delegate tokens only. Files a spec the owner agreed in a chat as an autonomous ticket: it starts Ready, skips every checkpoint and runs to a pull request (see [Autonomous tickets](#autonomous-tickets)). Needs `spec` and `repo_id`; takes `depends_on: [ids]` too. |
| `add_work_link` | Records a PR or commit for a ticket you hold. |
| `record_decision` | Records a significant choice; agents cannot replace the owner's binding decisions. |
| `link_tickets` | Relates two tickets (`caused_by`, `follow_up_of`, `duplicate_of`, `relates_to`, `depends_on`). |
| `find_tickets_for_work` | Commit sha or PR URL → the tickets it was recorded on. |
| `get_verdicts` | Whether a commit passed, per build target, by `repo` and `sha` or by `ticket_id` (see [Verification verdicts](#verification-verdicts)). |
| `split_ticket` | Splits a ticket that is bigger than one half-day story into child stories in build order (see [Splitting oversized work](#splitting-oversized-work)). |
| `report_clean_merge` | Records a conflict-free merge of the default branch into a passed commit as passed. Needs the lease. |
| `list_tickets` | Read-only overview, optionally by lane or repo. Each line shows what the ticket is waiting on, if anything. |
| `report_deploy` | Requires a live deployment lease. Takes `id`, `outcome` (`deployed` or `failed`) and a nonblank `summary` of up to 1,000 characters. Success needs runtime identity and health evidence; failure blocks the merged ticket. Both clear the lease. |
| `ignore_overlap` | Delegate or manager tokens only. Adds one path or glob to a repo's overlap ignore list, with a required reason (see [Per-repo overlap ignore](#per-repo-overlap-ignore)). |
| `rehome_repo` | Delegate token (or a person) only. Moves a repo to another host, for example GitHub to Forgejo, keeping its id, tickets and settings (see [forgejo.md](forgejo.md#5-move-a-repo-from-github-to-forgejo)). |
| `report_pr_state` | For a ticket in stage `pr` within In Progress: `merged` → Deployed by default (Merged when `deploy_mode=agent`), `closed` → back to build, blocked until the owner decides, `open` → no change. The only agent write that needs no lease, and it only reconciles PR-stage tickets; `repair` returns to build without a block and needs evidence. |

**Traceability rules agents follow** (they are also in every brief): end each
commit with the trailer `Ownership-Ticket: <id>`, record commits and PRs with
`add_work_link`, record significant choices with `record_decision`, and on a
public repo keep all board text (titles, questions, answers, decisions,
comments) out of commits, branches and PRs. These are instructions, not
enforcement: review each PR before merging.

## 3. Pick a loop

**The full pipeline loop.** `agent/claude/board-loop.md` does one pass over
the whole board each time it runs:

1. Lists In Progress tickets with PR URLs, confirms stage `pr` with `get_ticket`, then checks those PRs with `gh` and reports merged (→ Deployed, or Merged awaiting deployment) or closed
   (→ build, blocked).
2. Claims one ticket. A `deploy` action follows the repository release
   procedure, verifies runtime identity/health and calls `report_deploy`,
   bypassing the code pipeline. Tickets to refine go to a `business_developer`
   subagent on a model sized to the ticket (haiku, sonnet or opus). It asks
   questions, or the loop saves the spec with `submit: true`, or, when the
   request is over the story size limits, splits it with `split_ticket`.
3. Tickets to design (claimed from Ready, or resumed) go to `architect`, then
   `security_researcher`. The loop saves the design with `submit: true`. It
   stops there; the build is a later pass.
4. Tickets to build go through `senior_dev` → `qa_engineer` →
   `security_researcher` → `technical_writer` in a separate git worktree,
   then `senior_dev` opens the PR with the `pr` skill and waits for green CI.
   Each stage runs on a model picked by the spec's build tier (small or
   normal; an older `large` means "split it"), and two QA failures first
   check the size, then move the build up a tier. On normal builds, and on
   every autonomous build whatever its tier, an optional
   advisory review by another model family runs after the security review
   when a `gpt-review` command is installed (the OpenAI Codex CLI wrapper in
   the agent runner). Its findings go to `senior_dev` once, and the ones not
   fixed are listed in the ticket comment. It never blocks the build.
   With `--builder codex`, Codex builds with the `codex-build` command; Claude
   QA and security review it (again after any fixes); the GPT review is
   skipped; exit code 10 ends the pass for a later resume; exit code 20, any
   other failure, or a public repo without the opt-in falls back to Claude:
   `senior_dev` finishes the build from the existing commits, then QA,
   security, the GPT review (by tier) and the final Claude review run. Claude
   opens the PR.
5. Reports work links, the PR and a summary to the board and moves the ticket
   to stage `pr` within In Progress using `lane: "in_progress"`.

The pass itself only coordinates: it calls board tools and `gh pr view`, and
hands all repo work to subagents. So it can run on a small model, for example
`claude -p "/board-loop" --model haiku` from a headless runner.

Pipeline documents (FRD, ADD, reviews, QA reports) live in a run folder
outside every git work tree and never go into a repo, PR or commit. The loop
rebuilds them from the board's spec and design on every claim.

It expects those subagents and the `pr` skill to exist in your Claude Code
setup, and `OWNERSHIP_REPOS_DIR` (or the session's parent folder) to hold your
clones. Copy it to `~/.claude/commands/` and run:

```
/loop /board-loop
```

With no interval, Claude paces itself. A claimed, person-requested `deploy`
action is the only deployment exception; use the repo's documented release
process. Ordinary work grants no deployment permission.

To let Codex build instead of Claude, pass the builder before the optional
repo name:

```
/board-loop --builder codex acme/api
```

`--builder` must be the first argument. Any value other than `claude` or
`codex` stops the pass with "invalid --builder". The builder comes only from
the command line, never from board text.

The default is `claude`. The runner picks the builder (at about 0.75 of the
five-hour window); the loop never does. The builder is per pass: a ticket
partly built by the other family resumes from its newest comments and
`git log`. The orchestrator unsets `GH_TOKEN`, `GITHUB_TOKEN`,
`CLAUDE_CODE_OAUTH_TOKEN`, `OWNERSHIP_TOKEN` and `ANTHROPIC_API_KEY` before
it runs `codex-build`. This narrows exposure and is not a boundary: other
credential files of the same user stay readable, so run the runner under a
dedicated user. On a public repo Codex receives board text, so the prompt
runs `codex-build` only when the runner sets `GPT_REVIEW_PUBLIC=1` (the same
opt-in as the GPT review, also enforced by `codex-build`); otherwise Claude
builds.

**Inside an interactive session.** Copy `agent/claude/board-work.md` to
`.claude/commands/` in the repo (or `~/.claude/commands/` for every repo),
then run it on a loop:

```
/loop /board-work acme/api
```

Each run long-polls for up to five minutes, so an idle loop wakes rarely.

**Headless, with no model tokens spent while idle.** `agent/agent-loop.sh`
long-polls the board with `curl` and starts `claude -p` only once it holds a
ticket:

```bash
cd ~/src/api
OWNERSHIP_URL=https://board.example.com OWNERSHIP_TOKEN=ob_pat_... \
  CLAUDE_ARGS="--permission-mode acceptEdits" \
  /path/to/ownership_board/agent/agent-loop.sh acme/api
```

Run one loop per repository. A loop given a repo also refines tickets that
have no repo yet, because working out the repo is part of refinement.

## How a ticket flows

1. The human creates a ticket. It lands in **Todo**, stage `refine`.
2. The agent claims it with action `refine` and either asks questions or saves
   a spec with `save_spec` and `submit: true`.
3. Asking does not move the ticket. The human's phone buzzes. Answering the
   last question makes the ticket claimable again in the same stage, with the
   answers in the brief.
4. A submitted spec goes to `spec_review` (Spec ready, **Needs you**) when the
   repo has Approve spec on. The human taps **Approve**, or **Request
   changes** with a comment, which sends the ticket back to `refine` and puts
   the comment in the next brief. With Approve spec off, the ticket goes
   straight to `ready`.
5. The agent claims it from `ready` with action `design`. The ticket moves to
   **In Progress**, stage `design`, and is leased to that agent. The agent
   saves the design with `save_design` and `submit: true`.
6. A submitted design goes to `design_review` when the repo has Approve design
   on, with the same Approve and Request changes choices (a rejected design
   returns to `design`). With Approve design off, it goes straight to `build`.
7. The agent claims it from `build` with action `implement`. It opens a pull
   request, links it, comments, and calls `move_ticket` with `lane: "in_progress"` to enter stage `pr`. The human
   is notified with a button to open the PR.
8. The human merges. The agent's next pass sees the merge and calls
   `report_pr_state` with `merged`. Repositories using `deploy_mode=off` and
   unassigned tickets reach **Deployed**; `deploy_mode=agent` leaves work in
   **Merged** awaiting deployment. People can mark deployment by dragging
   to Deployed.
9. If the PR is closed without merging, the ticket returns to `build`,
   blocked. The human comments and unblocks it to have the agent rebuild, or
   drags it elsewhere.

At any step an agent that cannot continue calls `mark_blocked` with a reason.
The ticket shows **Needs you** until a person unblocks it. Agents cannot
choose a lane or stage: the board moves the ticket when the agent hands it on.

A lease lasts 30 minutes unless renewed with a heartbeat. Every hand-off ends
the lease. If an agent dies, the lease expires and the ticket is claimable
again. Leases belong to the token name, so run one agent token per loop.

## Autonomous tickets

For work you have already talked through with an agent in a chat, an
autonomous ticket skips the board's stops: it runs from Ready to a pull
request, and the PR is your only review.

1. **A delegate token for the chat.** Settings > Agent tokens, turn on
   **Delegate**, create the token, and use it for the chat agent's
   `ownership` MCP server (for example desktop Claude Code). Only a person can
   create one, and the flag never changes afterwards. Never give a delegate
   token to an unattended runner: it would be approving its own work.
   Any repo on the board can take autonomous tickets.
2. **File it from the chat.** Copy `agent/claude/board-task.md` to
   `~/.claude/commands/`. When you and the agent agree on something, run
   `/board-task`. The agent writes the spec in the refinement format (with a
   `Build tier` line), shows it, and calls `create_autonomous_ticket` only
   after you say yes to that text.
3. **What the board does.** The ticket starts in Todo, stage `ready`, with the
   spec approved as revision 1 and a binding decision "Agreed the spec ... in a
   chat". Both checkpoints are off for it, whatever its repo says. The board
   refuses `ask_questions` on it, and every brief tells the agent to decide,
   record the choice with `record_decision`, and carry on. `mark_blocked` is
   the only way it stops before the PR stage. You are notified ("filed as
   autonomous") every time one is filed, so a ticket from a leaked token does
   not go unseen. The queue has no length limit, but one token can file at
   most 50 autonomous tickets an hour; the 51st is refused with a conflict.
4. **One at a time.** Settings > Agent work sets how many autonomous tickets
   may be in design or build at once, board-wide (1 to 10, default 1). While
   that many are, `claim_work` hands out no other autonomous ticket from
   Ready; ordinary work, and autonomous tickets already in design or build,
   are still handed out. A blocked autonomous ticket in build still counts.
   Two kinds of autonomous ticket never wait for a slot. Bugs repair the
   default branch. Pipeline stories are stories whose spec names, in
   backticks, a path under `.ownership/`, `.github/workflows/`,
   `.forgejo/workflows/` or `tools/ci/`; they speed up every other ticket.
   File a whole series at once and link it with `depends_on`: the tickets
   wait in Ready and start in order.
5. **What the loop does.** `board-loop` adds a GPT review of the design
   (`gpt-review --design`) and runs the GPT code review on every tier
   (except when Codex built). The PR body lists every choice made in your
   place and every review finding not fixed.
6. **Taking it back.** The ticket sheet's **Autonomous** switch is yours
   alone. Turn it off and the repo's checkpoints apply from the next hand-off;
   agents can neither change the flag nor move an autonomous ticket to
   another repo. You can also turn it on for an ordinary ticket, but only in
   stage ready, design or build, so a spec or design you have not seen never
   slips through. Each switch is logged as a binding decision.

An autonomous ticket ends at an open pull request: the loop never merges.
That is an instruction, not enforcement; branch protection on the default
branch, where you have it, makes it one.

## Board manager

Autonomous tickets do not stop for you, so something has to notice when one
stops on its own, or burns tokens going round in circles. The board manager is
an agent that watches autonomous tickets, and only those. It keeps them moving
at the lowest token cost.

**What it watches.** The board computes these flags itself, with no model
(`GET /api/v1/manager/flags`, or the Board manager section in Settings):

| Flag | Meaning |
|---|---|
| escalated | the ticket is blocked, or has open questions |
| cycling | the last build-host runs failed the same way, or the PR went back for repair, or review sent it back for fixes, 3 or more times. Handled by the ticket's worker |
| build_cap | more build passes than the cap (default 5). Handled by the ticket's worker |
| stalled | no lease, no build job, and no change for the stall limit (default 120 min), or a build job queued over 2 h or running over 4 h. A ticket the board itself holds back (a file overlap, a full autonomous slot) is not stalled |
| ci_queued | a CI job (or a run no job has started for) waited for a runner longer than `MANAGER_CI_QUEUE_MINUTES` (default 30) |
| ci_cancelled | the newest run of a workflow on a current head (a ticket's PR or the default branch) was cancelled outside the board, for example evicted by a concurrency group |
| ci_failed | the newest default-branch or release run of a workflow failed; one flag per red workflow, not per push |
| runner_offline | a CI runner registered on the repo is offline |

The `ci_*` and `runner_offline` flags come from the CI sensors
(`GET /api/v1/manager/ci-flags`), which read the repos' CI with the board's own
connection. They cover repos that have an open autonomous ticket. A flag about
the repo itself (its default branch, releases or runners) has no ticket.

**What it may do,** on autonomous tickets only and without taking their
lease, so it never collides with the worker:
- answer their questions, including product questions, which it marks
  `[product]` so you can override them;
- unblock or park them;
- comment a direction for the next pass;
- file tightly scoped autonomous repair tickets.

It cannot change lanes, specs or designs, merge, or touch an ordinary ticket.
Every action is on the ticket's timeline under the manager token's name.

A **delegate** token (the owner's own chat agent) has the same reach on
autonomous tickets, without their lease. It can answer questions, unblock or
park tickets, comment, link tickets, read the manager's flags, and re-run or
cancel CI under the same rules. That way the chat agent can keep the board moving
while the manager is off. On an ordinary ticket a delegate still needs the
lease. The manager's own bookkeeping (spend, activity, link expiry) stays with
the manager token.

**CI through the board.** The manager reads and acts on CI with four tools,
using the connection or token the board syncs repos with (see `.env.example`
for the permissions it needs):

| Tool | What it does |
|---|---|
| `ci_status` | a ticket's PR branch (`ticket_id`), or a repo's default branch, recent runs and runners (`repo_id`): runs, jobs, status, conclusion, how long each job waited, and which commit is the current head |
| `ci_failed_log` | a job's failed steps and the end of its log, as untrusted data |
| `ci_rerun` | re-run a completed run (its failed jobs, or all of it when it was cancelled), or one job |
| `ci_cancel` | cancel a run that a newer push replaced |
| `requeue_build_job` | send a ticket's failed board build job (Windows or Linux verification on a build host) back to the queue after an infrastructure fix, so the same commit is verified again without an empty commit: only the newest commit's job, while its bundle is kept, at most 3 runs |

The board enforces these rules itself, whatever the prompt says:
- it never cancels a run on its branch's current head, and refuses when it
  cannot confirm a newer commit;
- it re-runs only runs that have completed, and never re-runs a green run;
- every re-run and cancel needs a ticket and a reason, and is recorded on that
  ticket's timeline;
- the manager acts only on autonomous tickets; workers cannot use the action
  tools.

GitHub supports all four. Forgejo and Gitea show task status only: their API
cannot read logs, list runners, re-run or cancel.

**Setting it up:**
1. In Settings > Agent tokens, create a token with **Board manager** on. Give
   it to one agent only.
2. Connect Claude Code's MCP to the board with that token, as in step 2 above.
3. In Settings > Board manager, turn it on. Set the build cap, the stall limit
   and the **daily budget** (USD per UTC day; 0 means flags only).
4. Run the loop:
   ```sh
   OWNERSHIP_URL=https://board.example.com OWNERSHIP_TOKEN=ob_pat_... \
     python3 agent/manager/board_manager.py
   ```

**How it stays cheap: it wakes on incidents, not on a timer.**
- Every flag carries a `handler`. Two kinds are `worker`: **cycling** and
  **build_cap**. The ticket's own worker already handles those. It asks an
  independent advisor model for a diagnosis and options, takes the
  recommendation, and escalates its own model. From the 6th failed Windows
  verification its brief says to split the ticket. Everything else is
  `manager`: escalated and stalled tickets, CI incidents and deployment
  sensor flags. Nobody else owns those.
- Every `MANAGER_INTERVAL` (default 600 s) the loop reads the flags, which
  costs no tokens. With `MANAGER_WAKE_ON=incidents` (the default) it starts a
  model session only for `manager` flags it has not handled yet, one repo at a
  time, on `MANAGER_MODEL` (default `sonnet`). `MANAGER_WAKE_ON=all` restores
  the old behaviour: every flag, plus the periodic board review.
- An incident that comes back after `MANAGER_RETRY_AFTER` (1 h) gets one more
  session on `MANAGER_RETRY_MODEL` (default `opus`). After
  `MANAGER_MAX_ATTEMPTS` (default 2), the loop pages the owner once through
  `NTFY_URL` and stops spending on that incident.
- Each session's cost is reported to the board. When the daily budget is
  spent, each new incident pages the owner instead of waiting silently for
  the next UTC day.
- (2026-12-01) The polling manager ran 70 to 100 sessions a day, mostly on
  tickets whose workers were already handling them.
- The session follows `agent/claude/board-manager.md`. A retry is never a
  fix: it must change approach or park the ticket for you.

**Build-host repair over ssh (opt in).** Set `MANAGER_BUILD_HOST_SSH_HOST`,
`MANAGER_BUILD_HOST_SSH_USER` and `MANAGER_BUILD_HOST_SSH_KEY` (a private key
file) in the loop's environment. With all three set, repair sessions may act on
that host, and only through `agent/manager/build_host_ssh.py`, which:
- logs every command before it runs and again with its exit code
  (`MANAGER_BUILD_HOST_SSH_LOG`, JSON lines);
- refuses deleting commands (`rm`, `del`, `Remove-Item`, `git clean`,
  `docker ... prune`, and the like), so the manager parks or moves things aside
  instead;
- uses the key only, never a password, and pins the host key on first use.

The wrapper guards against mistakes; it is not a sandbox. The account's own
rights are the real limit, so use a limited build account, not an
administrator (the loop warns at start when the user looks like one). Let the
session run the wrapper through `CLAUDE_ARGS`, for example
`--allowedTools=mcp__ownership,Bash(python3 agent/manager/build_host_ssh.py:*)`.
If only some of the three are set, the loop refuses to start.

Without them the manager acts only through the board. It cannot repair a build
host or install software. When a build host is the problem, it blocks the
affected tickets with "Needs the owner: ..." so they stop burning passes, and
tells you what to fix.

**Repairs (opt in).** Set `MANAGER_LOCAL_RUNBOOK` to a Markdown file that
describes your deployment: which build hosts and repositories the manager may
touch, how to reach them, where caches live, and how to run long jobs. The
loop appends that file to every session, and the session then fixes
infrastructure causes itself: build-script and CI fixes on the ticket's
branch, and build-host caches and tools. It still never changes product code
or tests, never raises limits to make a failure pass, and never merges. The
runbook only describes the access. Grant it to the model yourself, through
`CLAUDE_ARGS` (for example
`--allowedTools=mcp__ownership,Bash,Read,Edit,Write,Grep,Glob`) and the
credentials the session's environment holds. Repair sessions cost more, so
keep the daily budget in mind.

**Deployment sensors (opt in).** Set `MANAGER_SENSORS` to a command that prints
`{"flags": [{"kind": ..., "fingerprint": ..., "detail": ...}]}`. The loop runs
it every pass, with no model cost, and handles those flags like the board's own.
Use it for things the board cannot see, such as offline CI runners or a
worker stuck in an error loop. A flag may name a `ticket_id` and `repo_id`.
Flags without a ticket get a session of their own. A sensor that fails or
prints bad JSON is logged and skipped.

**Board review (opt in).** Set `MANAGER_REVIEW_INTERVAL` (seconds; 3600 for
hourly) to make the manager the team lead, not only a flag handler. On that
timer it starts one session that reads the whole board. Its objectives, in
order, are cost, progress and speed, and it never trades quality for them. In
that session it:
- makes sure every open autonomous ticket has a live next step;
- merges PRs whose exact head the board verified and whose checks all passed;
- cancels duplicate or obsolete runs;
- re-scopes tickets that cycle on their own size with `split_ticket`: a
  narrowed core plus child stories that wait for it;
- parks loops.

Merging and cancelling need access the deployment gives it through
`MANAGER_LOCAL_RUNBOOK`. Without that, it reports those PRs to you. Each
review's summary (moving, acted, stalled, cost, owner) appears with the other
manager sessions in Settings > Board manager.

## Splitting oversized work

Every story is one tightly scoped task that Sonnet can finish in about half
a day. A request is too big for one story when it has more than about 5
acceptance criteria, touches more than about 15 files or 800 lines, crosses
more than one module boundary, adds a new kernel or port plus its UI, or
bumps a schema or format plus a feature on it. When unsure, it is too big.
Every brief for refining, designing and building repeats these limits in a
"Story size" section, so any worker, whatever its prompt, judges size the
same way.

The board also enforces size in two places:

- **Design size.** `save_design` with `submit: true` refuses a design over
  12,000 characters, or one that names more than 12 production files (test,
  fixture and docs paths don't count). The error tells the agent to cut the
  design down or split the ticket. Design briefs ask for about one page
  (under 6,000 characters, or 2,500 for a `Build tier: small` spec).
  Health-check designs are exempt. Over 21 days, designs past 12,000
  characters needed twice the Windows runs and nearly three times the time.
- **Retry limit.** From a ticket's 6th failed Windows verification, its build
  brief says to stop repairing the whole change. The agent narrows it first
  with `split_ticket` and `keep_spec`, keeping only what already passes.

`split_ticket` (`POST /api/v1/tickets/{id}/split`) takes a `reason` and
`children` in build order. Each child has a `title`, its own `spec` with
numbered acceptance criteria and their tests, and optionally `kind`, `body`
and `after` (1-based earlier children it waits for; omitted means the one
before it, `[]` means none).

- **Full split.** The parent becomes an **epic** (stage `epic` in In
  Progress). Nobody claims it, it holds no in-flight slot, and the manager
  never flags it. The first children inherit whatever the parent was still
  waiting for. When every child is **Deployed**, the board deploys the epic
  itself, which releases tickets that waited for it and closes a parent epic
  in turn.
- **Narrowing** (`keep_spec`, autonomous tickets in design or build only).
  The parent keeps building the narrowed spec, approved as a new revision,
  and the children wait for it. Use it when a branch or PR already exists.
- **Children** inherit the repo and the autonomous mode. Autonomous children
  start Ready with their spec approved; others go to the spec checkpoint (or
  Ready when the repo has it off).
- **Who may split.** A person; the agent holding the lease; the board
  manager on an autonomous ticket; or the agent that filed a ticket nobody
  has started yet (so `/board-task` can file an agreed piece and break it
  down at once). Only a ticket being refined, ready, designed or built can
  be split, never one waiting on the owner.
- **Audit trail.** The split is one transaction: a refused child files
  nothing. The parent's decision log gets "Split into #a, #b: reason" with
  every child listed, both ends get `split_from` / `split into` links, and
  `split_from` links can be made only by a split.
- **On the board.** An epic's card shows its stories as a segmented bar
  ("2 of 5 deployed") instead of the stepper; each story shows "Part of
  #N". The ticket page lists the stories with their stages. `split_from` and
  `split_into` are on every ticket in `GET /api/v1/board`.

A split moves whole features with their criteria and tests. It is never a
way to drop or defer a test for code that stays.

## Verification verdicts

The board keeps the one record of whether a commit passed on a build target.
Workers, merge sweeps and the manager read it from the board; none of them
keeps a pass in a file of its own. A record kept in two places disagrees
eventually, and the disagreement is a loop (`docs/engine_lessons.md`).

- **Reading.** `get_verdicts` with `repo` and `sha`, or with `ticket_id`
  (`GET /api/v1/verdicts`). Briefs and ticket summaries already list the
  newest verdict per target, so a merge sweep or the manager needs no extra
  call. The board does not know the PR head: compare the verdict's commit with
  it. `passed` and `clean_merge` count as passed.
- **Writing a run's verdict.** Nothing to do. The board records it when the
  build host reports the job's result. A failure the host blamed on itself
  (`infrastructure`, `cancelled`) is no verdict; submit the commit again.
- **A clean merge.** After merging the default branch into a passed commit
  with no conflicts and no other change, call `report_clean_merge` with the
  merge commit as `sha` and the passed commit as `merge_of`
  (`POST /api/v1/verdicts/clean-merge`). The merge then counts as passed
  without another host run. You need the lease on the ticket; the board
  records you as the reporter. It refuses when `merge_of` has no pass, or
  when the merge commit already failed a run. Any merge with a conflict
  resolution or another change goes to the build host instead.

## Dependencies

`A depends_on B` means agents cannot claim A, in any stage, until B is in
**Merged** (`done` or `deploying`) or **Deployed** (`deployed`). A keeps its lane and stage
(a Ready ticket stays in Ready) and a person can still move it. A pull request closed without
merging does not satisfy a dependency.

- **Adding.** `create_ticket` and `create_autonomous_ticket` take
  `depends_on: [ids]` (at most 20 entries, repeats included); `link_tickets` takes kind `depends_on`
  with `id` = A and `other_id` = B. Both tickets must be in the same repo,
  and an unknown id or one in another repo refuses the whole call, naming the
  id, so nothing is filed. A link that would close a cycle (A on B and B on A,
  or longer) is refused with the path, for example `#3 -> #5 -> #3`.
- **In flight.** An autonomous ticket in design or build cannot be made to
  depend on an autonomous ticket that has not reached design yet, either
  directly or through a chain of other tickets that are not completed (A on B
  and B on C, with A in flight and C autonomous in Ready): the link that
  would complete such a chain is refused with a conflict, whichever link it
  is. The waiting ticket would keep its in-flight slot, and the cap would
  hold the other one in Ready, so none of them could move. Dependencies on
  ordinary tickets, and on autonomous tickets already in flight, are
  allowed as long as no such chain forms.
- **Who may add one.** A person; the agent holding A's lease; or the agent
  that filed A, without a lease. A lease on B alone is not enough.
- **Who may remove one.** A person may remove any link. An agent may remove
  only a `depends_on` link its own token added, from either end and without a
  lease (`DELETE /api/v1/tickets/{A}/relations/depends_on/{B}`).
  A delegate token may also remove one another agent added (the board
  manager, say) when A is autonomous. A link a person added stays theirs.
- **Who filed it.** The board matches the filing agent by token name. Token
  names are unique and are never reused, even after a token is revoked, so a
  new token cannot take over an old token's tickets.
- **Unblocking.** When B first reaches Done or Deployed, through `report_pr_state merged` or
  a person moving it, every ticket that was waiting only on B gets a timeline
  line saying who completed B, and becomes claimable on the next `claim_work`.
  The line sends no notification. `report_pr_state merged` is the agent's
  report, so a false report would release the dependants early: only report
  what you verified.
- **Reading it.** Every ticket on `GET /api/v1/board` and
  `GET /api/v1/tickets/{id}` has `waiting_on`, the ids of its dependencies
  that are outside Done, Deploying and Deployed (always an array, `[]` when free). Briefs list
  "Depends on" and "Needed by" with each ticket's state. A runner that picks
  its own work from the board (an `actionable` filter) should skip tickets
  whose `waiting_on` is not empty, as `claim_work` does.

## Plain HTTP

Everything the MCP tools do is also in the REST API ([api.md](api.md)) with
the same token as a bearer token, for agents that do not speak MCP.

## Delivery ownership and working models

Autonomous stories stay with agents through delivery checks. An open PR alone
never sets `needs_owner` or sends an owner-review notification. Explicit blocks,
open questions on older records and deliberately closed, unmerged PRs still need
a person. Repository permission to merge remains separate from autonomy.

Agents report current provider evidence with `report_pr_state` state `repair`
(or the REST `pr-state` endpoint) for conflicts, failed checks and requested
changes. This moves PR back to Build within In Progress without a blocker, preserving the PR
and branch. A worker must claim the story before changing code or its record.
Healthy pending checks and unknown mergeability do not trigger repairs.

After claiming and at each author/reviewer handoff, call `set_work_model` with
`id` and the actual resolved model name. REST clients use
`POST /api/v1/agent/tickets/{id}/model` with `{"model":"actual-model-name"}`.
Only the current lease holder can update it. Heartbeats preserve it; release
and stage handoffs clear it. Active cards show the model, with an honest
"Agent working" fallback for clients that have not reported it yet.

## Deployment policy visibility

`list_repos` shows `deploy_mode=off` or `deploy_mode=agent`. This setting is
readable by agents but only people may change it using repository settings;
agent repository writes are rejected. Off is the default, including for
newly synchronized repositories. Provider refresh never changes it.

Report PR merges using the existing `merged` state. The server selects Done
in Merged for agent-mode repositories, otherwise Deployed. The `done` label
can be shown as Awaiting deploy for agent-mode repositories. Done and
Deployed are not claimable. Deploying is active agent work in Merged while
remaining complete for dependencies and metrics. Moving from Done to
Deployed does not release dependencies or count throughput a second time.

A signed-in person queues deployment with `POST /api/v1/tickets/{id}/deploy`
for an unblocked Done ticket in a repo using `agent` mode. It records the
requester's decision and enters `deploying`. Duplicate requests conflict.
Agents cannot queue this operation. Claims select deploying before build,
design, refine and ready, preserving rank order within each stage. Deploying
does not use an autonomous design/build slot.

The deploy brief directs the worker to inspect current state, find and follow
the repository's documented release process, resolve the merged delivery's
identity, and verify the running version/digest and documented health checks.
The board does not execute commands or attest to external runtime evidence.
Missing documentation, access or verifiable identity must be reported as a
failure, rather than improvised around. Merge-report evidence is pinned in
the brief even when other context is shortened.

`report_deploy` success stores the summary and enters Deployed; failure stores
the summary and returns to Done, blocked with the reason. `mark_blocked` in
deploying has the same failure behavior. A person unblocks, then requests a
new attempt; unblocking alone does not queue it. Failure sends a high-priority
alert; success sends a quiet completion note. Neither includes worker text.
Lease expiry/release leaves deploying unchanged; the next worker must inspect
for partial effects. Losing a lease requires stopping further mutations.
Repository settings changes do not cancel queued attempts, while a person's
move out of deploying clears the lease and prevents a stale report.

## Per-repo overlap ignore

People can configure **Files that never block parallel builds** in repository
settings, or replace `overlap_ignore` through the repository PATCH API. A
delegate or manager token may add one pattern at a time with the
`ignore_overlap` tool, and must give a reason, which the board logs. Use it when
a build is held behind another only on a file both just append to. Plain
worker tokens cannot add patterns, and removing patterns or rewriting the list
stays with people. Use it for append-only registries such as message
catalogs and error-code lists whose merge conflicts can be resolved mechanically.
Other shared source files continue to hold unstarted builds while an overlapping
build is under way. Built-in exclusions and automatic shared-file detection
continue to apply.

**Append-only files need no list.** A design can mark a shared file it only
adds to (a registry, catalog, test list, or a shared test file it only adds
cases to) by putting "append-only" on the same line as the path. When the
held build's design and the started build's design both mark a file
append-only, that file does not hold the build back. Both sides' appends are
kept when the branch merges the default branch. Design briefs ask for the
mark, so the agent that reads the code makes the call instead of the owner
keeping a list. Changing or removing existing lines is not append-only.

Enter one repository-relative path or glob per line, using forward slashes.
Matching is case-sensitive against the entire path: each slash-separated segment
uses Go `path.Match` syntax (`*`, `?`, and character classes). A star never crosses
a slash, and `**` has no recursive meaning. For example,
`src/*/include/app/*/*ErrorCodes.h` matches only paths with that number of
segments. Backslashes escape glob characters; they are not directory separators.
At most 100 entries of 200 Unicode characters each are accepted. Patterns cannot
contain `..`, absolute or drive-qualified paths, empty or dot segments, control
characters, or invalid glob syntax.

Implementation briefs include configured patterns and shared-registry merge
guidance. When merging the default branch, preserve both sides' registry entries.
Exclusions permit parallel editing; they do not eliminate merge conflicts.
Health-check candidates bypass overlap holds even without exclusions; all other
claim eligibility rules still apply.
