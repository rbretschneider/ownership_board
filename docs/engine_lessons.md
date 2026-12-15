# Engine lessons: how autonomous tickets stall, and what fixed it

A living record. Each entry is a failure mode seen on a real board running
autonomous agents against a repository with a slow, scarce verification host
(one Windows build host, about 1.5 h per full run). Each entry gives the
symptom, the cause, the fix, and whether that fix is **permanent** (in code),
**mitigated** (a setting or workaround), or **open**. The last section is the
backlog of flow changes to make once the current milestone ships.

The theme throughout: **the engine stalls at the seams between components**:
the worker and the merge sweep, the worker and the manager, the branch and the
default branch. It rarely stalls inside any one of them. Every fix below
closes a seam.

## Failure modes

### The manager parked a failing ticket on an unrelated CI fix

| | |
|---|---|
| Symptom | A ticket waited on a CI-fix ticket for hours while its own new performance test failed on the build host at twice its budget. The manager had filed that CI fix as a duplicate of an open PR. Its spec said "no test is changed" while the policy test asserted the bug, so the fix could only publish unresolved. The owner was told to "add a runner" every pass. |
| Cause | The manager read only the provider's CI, where every code job was green, and never saw the board's own failing verdict. Nothing checked its links, its filings or its specs, and each session started with no memory of what it had already told the owner. |
| Fix | **Permanent.** Every manager flag carries the ticket's newest board verdict and its failing tests (fingerprints unchanged, so no extra sessions). The board refuses a manager `depends_on` from a ticket whose newest board build failed in its own code, and expires the manager's links after 6 hours. A manager filing must name its files and is refused when an open ticket names any of them. The runbook requires fix specs to put tests that assert the defect in scope, and the loop drops owner asks repeated within 24 hours. |

### Verification results thrown away

| | |
|---|---|
| Symptom | A ticket passed host verification three times and never published. Each pass was followed by another full run. |
| Cause | While the host ran, the worker released the ticket. When it resumed for the verdict, it first merged the default branch, because the verifier there had changed. That moved HEAD, so it queued a new run and never read the passing verdict. |
| Fix | **Permanent.** On resume, collect the verdict for the commit that was submitted, before anything moves HEAD. Record the pass. A later clean merge of the default branch into a passed commit skips the host. |

### A pass recorded in one place and checked in another

| | |
|---|---|
| Symptom | The merge sweep queued a repair every 5 minutes for a PR the worker had already accepted. Each repair was a strong-model pass that changed nothing. |
| Cause | The worker skipped re-verifying a clean merge of a passed commit, but recorded only the original commit as passed. The sweep looks up the PR's exact head and found no pass. |
| Fix | **Permanent.** The board stores the verdict per repo, target and commit (`verdicts`), written in the same transaction as the build job's result. A clean merge of the default branch into a passed commit is recorded there with `report_clean_merge`, by the agent holding the ticket's lease. The worker, merge sweep and manager read that one record (`get_verdicts`, or the ticket's `verdicts`). Switching the deployment's worker and merge sweep off their local files follows the board change. |

### Questions answered, then asked again

| | |
|---|---|
| Symptom | A ticket asked the same question every 10 minutes, eight times. The manager answered each one within minutes. |
| Cause | After N identical failures, the worker stops retrying and asks. It counted those failures from the last time a *person* answered, so a manager answer never reset the count, and the worker re-asked at once without changing anything. |
| Fix | **Permanent.** Any answered question restarts the count. After an automated answer, the worker asks again after 2 identical failures instead of N, so oversight continues without a loop. |

### A half-updated verification harness

| | |
|---|---|
| Symptom | Every run failed the verifier's own self-test in a few minutes, with "property not found". |
| Cause | The verifier is a set of files: the entry script, helpers it dot-sources, and self-test fixtures. The branch had the default branch's entry script and fixtures, but an older helper. The staleness check compared only the entry script. |
| Fix | **Permanent.** Staleness is checked across every harness file. If any differs and the branch is behind, the worker merges the default branch before verifying. **Open:** see "verify with the default branch's harness" in the backlog. |

### Cold dependency builds per slot

| | |
|---|---|
| Symptom | One ticket's runs always ended at the host's 3-hour limit, as an infrastructure failure, and were retried with no code change. |
| Cause | A secondary build stage kept its dependency cache in a per-slot folder. A run on any other slot rebuilt large dependencies from source. |
| Fix | **Permanent** for that repository: the cache is shared across slots and survives a timeout, and the stage moved to CI. The rule that matters: **a timeout is never retried without a change**. Warm the cache or fix the stage instead. |

### Healthy runs killed by time limits meant for hung ones

| | |
|---|---|
| Symptom | On one day, two tickets' Windows runs were stopped at 3 hours and started again from nothing, one of them during its last tests. The default branch's Windows CI was killed the same way, also at 3 hours. |
| Cause | Two separate limits with the same value: the build agent's command limit, and the forge's default cap on a CI job. A full run normally takes 1.5 to 2 hours, but a busy or slower host pushed healthy runs past 3. Nothing in the report separated "slow but progressing" from "hung". |
| Fix | Both limits were raised (agent 6 h, forge 7 h). The cost: a hung script can now hold a slot for up to 6 hours, so scripts must limit their own tests. **Lessons:** a total time limit is the last resort, so set it well above the slowest healthy run and catch hangs with per-test limits. When a log simply stops at a round number of hours, look for a limit before blaming the code. |

### A timing gate measured under load

| | |
|---|---|
| Symptom | Passing code failed "full QA exceeded 15 minutes". |
| Cause | The timed pass ran while the host ran two other verification jobs. |
| Fix | **Mitigated:** the host runs 2 jobs at a time instead of 3, and slow suites run once per ticket, not in every configuration. **Open:** a timing gate needs a quiet host, or must be measured outside per-ticket verification. |

### The same verification twice

| | |
|---|---|
| Symptom | Board PRs waited hours after their verification passed. |
| Cause | Hosted CI re-ran the same Windows build and GUI suites on the same single host, queued behind other jobs, as a required check. |
| Fix | **Permanent:** PRs from board branches skip the duplicate CI jobs, because their exact commit was already verified. Those jobs still run on the default branch and nightly. |

### Tests are most of a run

| | |
|---|---|
| Symptom | A full run took 85 min. The build took 19 min; tests took 63, and most suites ran in both configurations. |
| Fix | **Permanent:** quick suites run in Debug; slow suites (GUI, diagnostics, full QA) run once, in Release. The repository can still request every suite in every configuration. |

### One full run per queued ticket

| | |
|---|---|
| Symptom | About six makercad tickets waited in the Windows queue with rolling builds on. In a week the one host ran 233 failed runs (about 41 min each) against 68 passes (about 79 min each). |
| Cause | Rolling supersede only replaces a ticket's own older commit. Different tickets' commits each needed their own full run. |
| Fix | **Permanent, opt-in per repo:** batched verification merges up to the repo's batch size of queued commits into one run, passes each member for its exact commit, and bisects a red batch until the culprit runs alone ([amendment](amendments/batched-verification.md)). It pays only where red means a broken ticket. A new protocol field must reach only agents that understand it: an older agent would ignore `batch` and pass the lead commit alone, so the board gates batches on the agent version. |

### A flake check is only as fast as the commit's script

| | |
|---|---|
| Symptom | The first flake check (2026-11-18, #200) ran the full makercad suite, about an hour, instead of just the suspect test. |
| Cause | A flake check runs the ticket commit's own verification script. A branch cut before the script learned `OWNERSHIP_ONLY_TESTS_FILE` ignores the list. |
| Fix | **Mitigated:** the fast path arrives per branch as workers merge the default branch after the script change (makercad PR 151). A pass from a full run is still valid flake evidence, so the check is not cancelled. |

### A watcher that only watches

| | |
|---|---|
| Symptom | A supervisor logged "find the root cause" for a ticket at 14 attempts, and nothing acted on it. The board manager diagnosed a host fault correctly and handed it to a person. |
| Fix | **Permanent:** one watcher, the board manager, with an opt-in repair mode. It fixes build-script and build-host causes itself, under a deployment runbook. Sensors that need privileged access (container logs, the runner API) run separately with no model and feed flags to the manager. The old supervisor's model was retired. |

### A watcher that looks once

| | |
|---|---|
| Symptom | The manager looked at a ticket at 10 build passes and not again until 15. |
| Cause | The build-cap flag changed only at multiples of the cap. |
| Fix | **Permanent:** every pass over the cap, and every repeat of the same failure, is a new flag, with one session each. |

### Automatic waivers

| | |
|---|---|
| Symptom | A story passed its gate as "owner waived", although no person had waived anything. Another waived its own test failure and looped through 22 builds. |
| Fix | **Permanent:** an automated decision never waives a generic error or a story's own new tests. Only a person can waive. |

### Publishing at the fix-round limit

| | |
|---|---|
| Symptom | Three stories reached their limit of 2 fix rounds and were published with open P0/P1 review findings. Each then cycled through repair. |
| Status | **Open.** Publishing keeps the work visible, but the PR cannot merge, and every repair costs a host run. See backlog. |

### Deploying worker code

| | |
|---|---|
| Symptom | A fix was deployed, but the worker that took the ticket next still ran the old code. |
| Cause | Workers load their code at start, and restarts waited for an idle moment. |
| Fix | **Mitigated:** a script restarts each worker as soon as it is idle. **Open:** the worker should reload itself between passes. |

### Infrastructure blamed on a stale PR head

| | |
|---|---|
| Symptom | Overnight, the manager steered tickets well but missed every infrastructure blocker: bundle storage refusing uploads, a release dry run failing, a CI job silently cancelled by a concurrency group's single pending slot. Each time it blamed a stale PR head, and once it cancelled CI on a PR's current head with a raw provider token. |
| Cause | The manager could not see CI or the build infrastructure through the board, so it guessed from the ticket's timeline. Its CI access was a hand-made token with no guards. |
| Fix | **Permanent:** CI through the board. `ci_status`, `ci_failed_log`, `ci_rerun` and `ci_cancel` use the board's own connection under server-side guards (never cancel a current head, re-run only completed runs, every action on the ticket's history), and CI sensors raise flags for queued, evicted and failed runs and offline runners. The runbook checks infrastructure first. Build-host ssh is opt in, logged, and refuses deletes. |

### A spec no wall clock can pass

| | |
|---|---|
| Symptom | A perf-budget bug looped for days. Each pass tightened the threshold to meet "the budget catches a 2× slowdown", and each Windows run then failed on ordinary noise. The fix-round limit published it to the owner unresolved. |
| Cause | The acceptance criterion asked a single wall-clock p95 on a shared verification host to pass normal runs and fail every 2× run. The run-to-run spread on that host was itself about 2×. Neither the refiner nor the manager checked the criterion against measured noise. In the meantime the measurement fix it needed had merged from two other tickets. |
| Fix | The owner waived the criterion. The branch was reset to the default branch plus a short amendment with the evidence. **Lesson:** before a perf criterion is accepted, compare it with the host's measured spread. Before repairing a ticket, check whether the default branch already fixed it. |

### Cold dependency cache behind a red default branch

| | |
|---|---|
| Symptom | CI queues reached about 2 hours, and Linux legs took 70–90 min instead of 10–20. |
| Cause | A presets edit changed the dependency-cache key. The job that saves the cache depended on every test leg passing on the default branch, and a new GL timing step failed there (no GL context on Linux), so the cache was never saved. Every leg rebuilt the native dependencies from source. |
| Fix | Restores fall back to the newest archive set (safe, because archives are ABI-addressed). The warm job runs after the legs whatever their result. GL timing runs only on the GL runner. **Lesson:** never gate a cache warm on tests passing, and check cache hit rates whenever queue times jump. |

### Tickets blocked for the manager's own missing access

| | |
|---|---|
| Symptom | Overnight, three autonomous tickets were blocked with "Needs the owner: push this commit to GitHub" and "restore the manager's login to idaho". Nobody acted, so they sat for hours. |
| Cause | The repository had moved to another forge, and the workers were stopped on purpose until the new forge's agent access was turned on. The manager's deployment notes still described the old forge and the old host address. It could not see the new forge, and the build host refused its key from the new address. So it turned its own blind spots into owner blocks: two asked for pushes to a forge nobody used any more. A third blamed a run that had only hit the host's time limit under load. |
| Fix | The notes now describe the new forge, and the host accepts the manager's key from its new address. Owner blocks are for product decisions only. Missing access, paused workers and host failures go in the session summary, and an incident that survives two sessions pages the owner automatically. **Lesson:** when you move the board or a repo, update the manager's notes and every host's allowed addresses in the same change. A blocked ticket is the most expensive way to report an infrastructure problem. |

### Workers fenced off from the new forge

| | |
|---|---|
| Symptom | After the forge's agent access was turned on, every worker failed its first fetch with a bare "exit status 128", and one ticket went into a 30-minute cool-down after four identical failures. |
| Cause | The workers' egress fence allows only listed LAN addresses, and the new forge was not on the list. The worker discarded git's error text, so the logs gave no clue. The same fetch from a throwaway container worked, which pointed at the cache, not the network. Once the fence was open, the next failure was a handed-over worktree whose origin still named the old forge. |
| Fix | The new forge is open to the worker's supervisor process only (the model user stays fenced). Failed git calls now carry git's own error. Handed-over worktrees from the same repo on its old host are accepted. **Lesson:** a repo move touches every network fence between the workers and the forge, and a failure report that drops the tool's own error text costs an hour of guessing. |

### A green build, then nothing

| | |
|---|---|
| Symptom | On the new Windows VM host, every mix3rr verification ended "infrastructure" right after a green Release build. No test ran. The worker filed a repair ticket against the repo's harness. |
| Cause | The agent ran a whole assignment in one Windows Job Object. After `dotnet build`, Windows refused to put `dotnet test` into that same job ("access denied"). The agent wrote the real error only to `agent-error.txt` in the host's job folder, so the board report stopped at the build. Before that, the host's first jobs came from repos whose targets had no capability tags; with no tags, they matched the new host. It took MakerCAD jobs it could not run and recorded failed verdicts. |
| Fix | Each command now gets a fresh job (PR 171). New MakerCAD jobs require `gl`. Separately, desktop UI tests on Windows hosts need runners started via `conhost.exe --headless`, so no visible console window holds the foreground. Stopping a scheduled runner task kills only its first process: kill the whole old tree, or two runners serve one registration. **Lessons:** put an "infrastructure" cause in the report the worker sees, not only in a host file. Tag every target before adding a host. |

### A host move that left its schedulers behind

| | |
|---|---|
| Symptom | A few days after the fleet moved to a new host, its disk kept filling: stale images, worker scratch builds, job dirs left by killed CI runners, and checkouts of blocked tickets holding full C++ builds. One ticket had a dozen parked copies. |
| Cause | Cleanup on the old host ran from a crontab (scratch reaper, weekly image and build-cache prunes). The move carried the containers and their compose files, but not the crontab, and the new host had no cron. The worker janitor also had two gaps: it left in-flight ticket checkouts alone however long they sat idle, and it kept unpushed parked copies forever. |
| Fix | **Permanent.** Host cleanup is a script driven by systemd timers on the host: a daily scratch reaper, CI job dirs idle for a day removed every 6 hours, and weekly image and build-cache prunes. The worker janitor now drops git-ignored build output from in-flight checkouts nobody wrote to for 6 hours (it runs between claims, so never mid-work). After 2 days, it saves unpushed parked copies (commits, tracked edits and non-ignored untracked files) as verified git bundles, then removes them. Bundles go when their ticket is done. **Lesson:** every component cleans up after itself in code, and a host move must carry its schedulers along with its containers. |

### Green PRs read as "running" forever

| | |
|---|---|
| Symptom | The owner asked why CI took 18 hours. CI runs finished in minutes, but green PRs that had passed board Windows verification sat unmerged for 9–18 hours. PRs with unresolved review findings were never sent to repair. |
| Cause | The repo's CI began skipping most of its jobs on every PR, depending on which paths changed. The forge adapter that turns forge commit statuses into check runs mapped success, failure, error and warning, but not `skipped`. An unmapped status read as in progress, so the PR sweep held every PR as `running`. A human merging by hand during a watch hid the bug until the watch ended. |
| Fix | `skipped` maps to a completed, skipped check, which the sweep already counts as passed. The next sweep recorded the two PRs merged by hand and sent the two held PRs to repair; workers claimed them within seconds. **Lessons:** a status mapping must fail loudly on a value it does not know, not default to "in progress". A PR that has been "running" far longer than any CI run takes is a sweep alert, not a wait. |

### Repair rounds against broken CI runners

| | |
|---|---|
| Symptom | For a day, every makercad PR went red on Linux and was sent back for repair over and over (#318 19 builds, #421 16, #420 10). Workers reported "log unreachable" or "unrelated failure" and pushed again, or changed nothing. `main` went red too. |
| Cause | Infrastructure, not code. First, the CI runner ran as PID 1 and never reaped orphaned processes. Each runner hit its process limit, so every job died at checkout. Next, with the host disk nearly full, a dependency install left half-removed libraries in the shared build cache on all four runners, so the sanitizer builds could not configure. Workers could not read the CI job logs, so they could not tell an infrastructure failure from their own. The sweep counted every red check as the PR's fault. |
| Fix | Runners got an init process (`init: true`). The broken cache roots were set aside so they reinstall from the binary cache. The compile cache was capped lower to free disk. **Lessons:** a red check whose log shows the job never reached the build (checkout aborted, configure failed in a dependency cache) is infrastructure. It should page the host owner, not send the PR to repair. Workers need read access to CI job logs, or every infrastructure failure turns into a blind repair round. Every long-running container that spawns children needs an init. |

### A host warning read as the cause of a failure

| | |
|---|---|
| Symptom | The merge sweep had just learned to re-run CI failures caused by the host instead of sending the PR to repair. Its first live check found that a default-branch run with real test failures (a solver timing budget, missing UI captures) would have been re-run and parked. |
| Cause | The classifier treated a known host message as a host failure wherever it appeared in a job log. That message comes from an artifact-upload step marked continue-on-error, so it is printed in jobs that also failed for real. |
| Fix | Dropped that message as a signature. Any test or build failure in the log (failed test cases, compiler or linker errors, required outputs never generated) now rules out "infrastructure". **Lesson:** classify a failure by what actually stopped the job, never by a warning that also appears. Only call a failure infrastructure when no code-failure marker is present. Check every new classifier against real recent failures before trusting it. |

### Superseded default-branch runs holding the runners

| | |
|---|---|
| Symptom | PR CI queued for an hour or more while the runners were "busy", and the queue-stall alert fired. |
| Cause | CI runs for default-branch commits that newer merges had already replaced kept running, twice in one night. Each held half the Linux runners. Cancelling them was a manager task, and the manager only wakes on incidents. |
| Fix | The merge sweep now cancels open push runs on the default branch whose commit is no longer the head, once per pass, and only when a run for the head exists. **Lesson:** queue hygiene that must happen on every merge belongs in a deterministic loop, not in a model that wakes on incidents. |

### A power cut that stranded the Windows build host

| | |
|---|---|
| Symptom | After a power cut, every server came back, but the release ticket's Windows build stayed queued with no host taking it. The Windows CI lanes stopped picking up jobs, and a PR run sat "blocked" for good. |
| Cause | The Windows host's build agent and CI runners start from logon-only scheduled tasks. They started while the board and the forge were still booting, failed to connect, exited, and nothing started them again. Separately, the forge restarted while a PR run was settling a job the outage had killed, so the jobs depending on it stayed "blocked" instead of resolving to skipped. |
| Fix | Each task now has a second trigger every 5 minutes, with "ignore new instance" set, so a stopped agent or runner restarts within 5 minutes and a running one is left alone. The wedged run was cancelled and re-run. **Lesson:** a service that must reach another machine cannot rely on one start attempt at boot. Give it a retry or a periodic start. After any outage, check runs left in a non-final state, not only the hosts. |

### A whole-run re-run that never finishes

| | |
|---|---|
| Symptom | A PR whose real jobs had all passed, the aggregate gate included, sat for 4.5 h without merging or going to repair. The queue-stall alert fired even though runners were idle. |
| Cause | The run had been cancelled and re-run as a whole, to clear jobs an outage killed. A whole-run re-run resets every job, including one gated to manual dispatch that had been skipped. Forgejo left that job "waiting" for a runner that never comes, instead of evaluating its condition again. The run never reaches a final state, so the merge sweep keeps reporting it as running. |
| Fix | Cancelling the run again settles it: the passed jobs keep their status and the stuck job becomes "cancelled". The sweep's re-run should re-run only the failed jobs, through the forge's per-job re-run endpoint, not the whole run. **Lesson:** a recovery action must leave the system in a state its own loop can finish. After any re-run, check that the run can reach a final state, not just that it started. |

## Principles these taught

1. **One source of truth per fact.** A verdict, a waiver or an answer kept in two
   places (a worker file and the board, say) disagrees eventually, and the
   disagreement is a loop.
2. **A retry is never a fix.** A rerun without a change is waste; so is a
   question re-asked without new evidence. Every loop above was missing this
   check somewhere.
3. **Watchers must act.** A sensor that only logs is noise. The component that
   notices a problem should own fixing it, within written limits.
4. **Count everything from the last decision, whoever made it.**
5. **Measure the slow resource first.** Most delay was queue wait and duplicate
   verification, not agent speed.
6. **Slow and forward beats fast and looping.** Every ticket needs a live next
   step: a running job, a queued pass or a concrete direction. A ticket with
   none is stalled, whatever its speed.
7. **Quality is not traded for flow.** Speed comes from removing waste: duplicate
   runs, loops, cold caches. It never comes from waiving findings.

## Backlog for the flow overhaul

Ordered by expected effect. Each item is generic; the per-repository details
live in that repository's settings and verification script.

1. **Verdicts in the board.** *Built: the `verdicts` record and API; the
   deployment's scripts switch over next.* The board stores pass/fail per commit and target,
   plus "clean merge of a passed commit" equivalence. The worker, merge sweep,
   manager and merge reflex all read the same record. This removes the whole
   class of record-in-one-place loops.
2. **Verify with the default branch's harness.** Run the default branch's
   verification harness against the ticket's code, instead of the branch's own
   copy. A ticket that changes the harness becomes a harness ticket, verified
   by the harness's own self-tests first. This removes stale and mixed harness
   failures.
3. **Merge train** (see [merge_train.md](merge_train.md)): a fast per-ticket
   check, one full run per stack of tickets, and splitting on failure.
   Per-repository policy, tuned by the manager.
4. **Fix-round limit goes to the manager, not to a PR.** At the limit, the
   manager re-scopes. It narrows the ticket to its core acceptance criteria,
   splits off a follow-up, or names the one failure to fix. Publishing with
   open P0/P1 findings stops.
5. **Question protocol.** Every question has an owner: the manager for
   autonomous tickets. The board de-duplicates identical open questions, and an
   answer resets every counter that depends on it.
6. **Host capacity as data.** Queue wait, run time and contention per host are
   shown in the app (the card clock is the start). They drive the host's job
   limit and when to add a host or a GPU.
7. **Worker reload between passes**, so a deployed fix applies to the next pass
   without a restart.
8. **Cost per ticket**: model tokens and host minutes on every card and in the
   stats. Waste shows up as the cost of a ticket that did not move.
9. **Planning rules enforced at filing:** story size, dependency order and
   shared-file overlap. The tickets that looped longest all edited shared
   harness files.
