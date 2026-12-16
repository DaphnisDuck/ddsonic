# ddsonic Release Acceptance

Tests say the code does what its author meant. Acceptance asks a different question: does ddsonic, as built for release, do what it promises a user? The rc.3 report that albums saved in YouTube Music never appeared was found by using ddsonic, not by a test. This is the system for finding such things before a candidate is published, and for showing afterwards what was checked.

This page says how it works. The cases are in [acceptance/cases.yaml](acceptance/cases.yaml), what each list promises in [acceptance/semantics.md](acceptance/semantics.md), and the manual procedures in [acceptance/human.md](acceptance/human.md) and [acceptance/live.md](acceptance/live.md).

## Three layers, in this order

1. **Automated code validation.** GitHub runs `go` (`make ci-core`) on every pull request, push to `main`, release tag, and manual CI run. The `sdk-contract` job runs for those events too, except when a pull request's entire diff is confined to `README.md`, `CHANGELOG.md`, or Markdown under `docs/`. If CI cannot verify the diff, it runs the contract. Locally, run `make tools` once, then `make ci` for both sets of checks.
2. **Runbook and workflow acceptance.** The scripted cases below, then the manual and live cases checked by following a runbook (reviewer `agent`), against the candidate.
3. **Human exploratory acceptance.** A person, on the same binary, **after** the runbook pass is green.

A later layer does not start on a red earlier one.

## What exists today, and what does not

This is the first slice. Read the three columns as three different things.

| | State |
|---|---|
| **Executed by the tooling** | The scripted cases: 6 on the binary under test, 11 in-process, since YouTube Music's retirement (v1.1.0's catalog had 11 and 13). `make acceptance` runs them on a local build |
| **Release mode** | Identifying a draft release's archive and running the cases on the binary extracted from it; also covered by tests on synthetic archives. **For v1.1.0** (T4 in [its release record](releases/v1.1.0.md#evidence-and-scopes)), on v1.1.0's catalog: the 11 binary cases passed on the final Linux binary, with the independent limits; the 13 in-process cases rest on package-level CI at the final commit, with no per-test PASS and no stock runner exit. **For v1.2.0** ([its release record](releases/v1.2.0.md)), on the current catalog, at the exact stable source `ba01357d6134855f5db5ada1b5c67b9e570cad3d`: the 6 binary cases passed on the binary extracted from the stable Linux archive, and the 11 in-process cases passed on the stable source, 17 of 17 scripted. No raw harness run of the full gate exited 0: the stable run was given no hand-recorded results, so it reports the cases executed by hand as not run |
| **Cataloged, executed by hand** | 2 manual deterministic cases, 6 live-provider cases, 3 human cases since YouTube Music's retirement (v1.1.0's catalog had 2, 10 and 4). Runbooks exist. **For v1.1.0** (T5), the 16 hold only at the scopes its release record lists, not as 16 final-binary PASS; LIVE-SPOT-005 was not run, and no gate run exited 0 (T8, an owner exception for v1.1.0 only). **For v1.2.0**, none was executed again on the stable build: the accepted v1.2.0-rc.1 human and live results are carried forward, because the stable build's production code is unchanged from rc.1 (the only source difference is one test's expectation). LIVE-SPOT-005 is partial on rc.1, and its remaining live assertions are deferred |

A development run (`make acceptance`) proves the cases and the harness work. It is never release evidence, and its summary says so in its first line.

## Lanes

A case's `lane` says where it executes.

| Lane | What runs | What it can and cannot show |
|---|---|---|
| `binary` | A ddsonic executable in an isolated home, driven through a terminal (tmux) | The built program, end to end, offline: no provider account |
| `go` | Go tests in the checkout, in-process | Real sync, catalog and library code over a fake Spotify client that the test can change, fail and block. Not the release binary, and not Spotify's real client or session |
| `manual` | A person following a runbook | Whatever needs judgement, ears or a real account |

**The `go` lane tests the checkout's source, not the release binary.** In a release run it is allowed to count only when the checkout's production code is the release's source commit; otherwise those cases are `blocked`.

### The binary harness

Each case gets its own environment (`acceptance/harness`):

- a fresh base directory with a **short path** under `/tmp`, holding its own home, config, data, cache and music folders. Runtime files are short-lived and the IPC socket's path has a limit ([files.md](files.md)); evidence is kept elsewhere, below;
- an environment with nothing inherited: no real home, no `DDSONIC_CONFIG_DIR`, a `PATH` that holds only the harness's own `bin`;
- **no session bus**, so the desktop's media keys and MPRIS name are untouched;
- **ALSA's null device**, so everything plays and nothing is heard;
- **no network, enforced by the kernel** (next section). The status line of a deterministic run therefore shows the radio directory failing to load; that is expected there;
- its own tmux server. Keys go in with `send-keys`, the screen comes back with `capture-pane`, and the player's own `remote state` answers what the screen does not show.

Waits poll for a condition with a time limit and check that the player is still alive; nothing sleeps and hopes. A screen is identified by its breadcrumb before anything on it is read. Where membership matters it is checked twice: on the screen, and in a copy of the catalog file. "This row is absent" is asserted only after a completion point: the sync's recorded finish, and the fake's request log showing the reads were made.

### Network isolation

Every scripted case is offline and fake-backed, and **runs only where the kernel isolates it from the network.** Linux is the platform the rc.4 automated run is made on.

- The runner starts each lane's test process in a new, empty network namespace (`unshare --user --map-current-user --net`): a loopback interface that is down, and nothing else. The player and everything else the case starts are its children and inherit it.
- **It is verified, not assumed.** The process that runs the cases writes down the namespace it is in and the interfaces it can see before it does anything else, and the runner checks that record for every run: not the host's namespace, loopback only. Each binary case checks again from the inside (its namespace, its interfaces, and that reaching an outside address fails with "network is unreachable"), and once more that the running player's process is in that same namespace.
- **Where it cannot be established, the cases are `blocked`.** No `unshare`, user namespaces switched off, another operating system: the scripted cases are not run, and are never reported passed or not applicable.
- Proxy variables that point nowhere are also set, as a second line. They are not the isolation, and neither are DNS settings or environment variables.
- **Live Spotify cases run outside it,** on purpose: they need the real service.
- **macOS** has no equivalent here. Runs there are supplemental: they cannot claim isolation, their scripted cases are blocked, and they do not stand in for the Linux run.

### No `yt-dlp`

ddsonic no longer runs `yt-dlp` ([yt-dlp.md](yt-dlp.md)), so the harness has no fake one. No case had installed it since YouTube Music was retired ([youtube.md](youtube.md)), which took the cases it served. What went with it:

- `acceptance/fakeytdlp`, the fail-closed fake that answered only the invocations a case scripted;
- the harness's `InstallFakeYTDLP` and the fixtures a case drove it with (`Script`, `Requests`, `Count`, `Rejected`, `RequireNoRejections`);
- its supervisor over an abstract Unix socket, and the accounting that failed a case for any invocation rejected, failed or unaccounted for;
- the marker it left for an invocation in progress;
- its request log and failure notes among a case's captures;
- the host's `yt-dlp` version in a run's identity.

Network isolation is unchanged: every scripted case still runs offline, in its own network namespace, as above.

The web pages yt-dlp played are refused before any request is made. The Go tests of each route cover that ([yt-dlp.md](yt-dlp.md)); no binary case drives it.

## The case catalog

[acceptance/cases.yaml](acceptance/cases.yaml) is the one list of what is checked. A case names what it checks and where its procedure lives; it holds no steps.

| Field | Values |
|---|---|
| `id` | `AREA-000` or `AREA-PART-000`, unique |
| `area`, `title` | Free text |
| `semantics` | A row of the catalog's `semantics:` section: the promise this case tests |
| `tier` | `deterministic` or `live` (real accounts; always manual) |
| `driver` | `scripted` or `manual` |
| `lane` | `binary`, `go` or `manual` |
| `runner` | A scripted case's Go test: `<package dir>:<TestName>` |
| `procedure` | A manual case's steps: `<runbook>#<heading anchor>` |
| `reviewer` | `assertions`, `agent` or `human`; `agent` is the historical schema value, kept for compatibility, for a case checked step by step from its runbook |
| `applicability` | When the case applies |
| `gate` | `required` (gates a release) or `advisory` |
| `implemented` | `false` for a scripted case whose runner does not exist yet; it cannot pass |
| `since`, `regression_of` | The candidate that introduced it; the report it guards against |
| `inapplicable` | The only circumstances in which the case may be recorded `not applicable`: the `releases` and `platforms` it names, a `reason`, and `covered_by`, the other required cases that supply the coverage instead |

`make acceptance-validate` checks, and fails on any of: a missing or unknown field; a value outside the table; a duplicate ID; a `semantics` that is not a row; a runner that is not an existing test, or that two cases name; a procedure whose heading does not exist; a test in `acceptance/binarycases` that no case names; an `inapplicable` entry with no release or platform, no reason, or no covering case that is required and always applies; anything after the file's first YAML document (a second document would otherwise go unread).

**An invalid catalog fails closed.** Nothing runs on one, and a problem with a release-gating case blocks the gate whatever the results say.

## Running it

```sh
make acceptance-validate   # check the catalog
make acceptance            # run the scripted cases on a local build (never release evidence)
```

A release run is given the candidate's files. It downloads nothing and does not create, edit or publish a release:

```sh
go run ./acceptance/cmd/acceptance run \
    --archive ddsonic-1.0.0-rc.4-linux-amd64.tar.gz \
    --sums SHA256SUMS \
    --version v1.0.0-rc.4 \
    --source-sha <the 40-character commit the tag points to> \
    --manual manual-results.yaml \
    --triage triage.yaml
```

It prints the summary for the release record and writes the evidence bundle. It exits non-zero while the gate is not met. `--manual` takes the hand-recorded results, which must name this exact candidate ([acceptance/human.md](acceptance/human.md#recording-what-you-find)).

### The go-librespot contract gate

```sh
make sdk-contract
```

This is a separate gate, and it is mandatory: for the full validation of a change to the Spotify session code, for every release candidate, and for any change that touches the boundary with go-librespot or the version of it that `go.mod` selects. It is not part of `make check`, `make test` or `go test ./...` (it is behind the build tag `sdkcontract`); `make ci` runs it.

To run the full CI workflow on demand, open **Actions → CI → Run workflow** on GitHub and select a branch in this repository. For a fork branch, check it out locally and run `make sdk-contract` from that checkout.

It runs eighty-six tests inside go-librespot's own packages, in the tracked replacement of the pinned version (v0.9.1 with the patch series recorded in [upstream.md](upstream.md#the-local-go-librespot-replacement)), that pin what ddsonic's session code relies on and the exported API does not say: that the access point's `Done` closes before `Close` can block, that a stalled audio key request is released by it, and before it is committed by its own context, that the first audio chunk request ends with its HTTP client's context, that an identity getter waits for a lock a reconnect holds, and that an MP3 decoder is released by `Close` and nothing else. Seven of them (added 2026-10-13, for the aged first play) run the real access point and key provider against a synthetic access point on loopback TCP, whose connection the test closes from the peer's side: a first key request on a connection nobody closed is answered, serviced or not (two controls); an access point nobody services answers no ping and does not notice the close, and the first key request written to the closed connection, which v0.9.1 lost until its 15-second deadline, now ends at once with `ConnectionReplacedError{1, 2}` when the reconnect publishes, and is not sent again; one serviced the way ddsonic services it answers pings, re-authenticates by itself when the peer closes, and answers the first key request made afterwards; a key request in flight across a reconnect is not sent again by the SDK and ends by itself with `ConnectionReplacedError{1, 2}` as the access point's generation moves from 1 to 2, and a request made again is answered; an access point whose reconnect fails for good closes itself, after which a key request fails at once; and closing an access point ends its key writer and receiver, receive loop and ticker, with no answer needed from the server, while a late answer for a replaced request is dropped by the old provider and reaches nobody else (two rounds leave nothing of the old access point running). Forty-three (patch 0002, 2026-10-14) pin the patched access point and key provider, one or more rows each of the design's governing test table, with hooks in the patched code as barriers (none is set in production): connection generations and their announced publication (T-I1, T-A1-T-A3), the hook's domain and one owner per access point (T-H1-T-H4, T-S3-T-S6, S41, S42), the entry refusals (T-E1, T-E2), the receiver's `Done` and closed-subscription fences (T-R2-T-R4, including twenty bounded real-AP trials and a deterministic run of each branch through a subscription the test owns), the outcome that stands (T-R5a-T-R7, S19′), ordering and progress (S20″, S21′, S27a, S27b), replacement against expiry (S25, S26, S26b, S32-S38, S44, T-D1, and the unchanged 15-second window), no resurrection (S35, T-R1), a failed write on an unchanged connection and `Done` before that result is decided (S3, S4, L4), a queued request cancelled before it is committed (S6), callers cancelling while the service's first subscription waits behind a reconnect (S13), and the last sequence number issued once (S17). Four more are base-compatible mechanism probes for S2, S5, S7 and S13: they use only what v0.9.1 already has (what the peer receives, when callers return, goroutine stacks, the access point's subscriptions, and, for S7, whether an answer found no live request, read through a per-stage adapter because v0.9.1 keeps its requests in a map local to its pump goroutine), pass against the active tree and fail against the base. Thirteen (patch 0003, 2026-10-15) pin the reader's single-flight prefetch admission: C1-C10 and three controls of C9 (a bounded join, a late result, the deadline boundary). Three (patch 0006, 2026-12-01, #81) drive the real CDN quarantine map against loopback hosts through a client shaped like ddsonic's stream client: a setup cancelled before the first chunk's headers or within its body, or begun on an ended stream, quarantines no host and asks no further host, and a later live setup asks the first host; a host answering 503 is still quarantined, also when a cancellation follows in the same setup. They compile against the base, where the cancellation assertions fail. Two (patch 0008, 2026-12-02, #71) drive the check NewStream makes of a decoder it has constructed, with a stand-in decoder: one rejected by its sample rate, its channels or a failed seek is closed once, before the rejection, which stays the error returned; one accepted is not closed, with or without a seek. They are compiled into the active tree only. The runner starts from the toolchain that built it, checked against the repository's pin (Go 1.27.5); uses private, empty caches and an offline module source verified against `go.sum`; authenticates the upstream base against the provenance's go.sum hashes, applies the recorded patches to it and requires the result to be the tracked tree, byte for byte and by its recorded dirhash, and requires the tracked tree with its patches reversed to hash to the upstream base (so the source archive alone can check its SDK bytes); stages a byte-identical copy of the tracked tree outside the module cache; builds a scratch module that is the repository's `go.mod` and `go.sum` plus one replacement, and checks its graph against the repository's; and requires all eighty-six tests to be shown to have run and passed under the race detector. It then runs the symbols gate (`tools/sdkgate`, [upstream.md](upstream.md#the-local-go-librespot-replacement): T-S1 with its source controls, and T-S2), the behavioural mutations B1 and B2 of the staged tree, each of which must turn its contract test red with the failure it is for, and patch 0003's negative controls M1-M3 (M2 is the authentic unpatched reader), each of which must turn exactly its declared assertions red; a timeout, a build failure, a panic or a data race is no red. Then it binds the guard bypass of its composed stage and runs that stage: sixty-two tests that drive ddsonic's real Spotify session code with the patched SDK against loopback fixtures (episodes and Vorbis are not covered there), and six child controls, each of which must end exactly as declared. Alongside the composed stage, the stock stage stages rc.4's Spotify code, from an authenticated archive in the repository, against authenticated upstream v0.9.1, where two probes must find rc.4's two known failures (no same-session reopen after a replaced connection; a cancelled key request's late answer taken). Three of them (Slice B, 2026-10-14) drive the real CDN quarantine map of one `Player` from two goroutines released together (concurrent failures; concurrent successful deletes on a populated map) and probe, with nothing else using the player, that its lock is free inside every CDN round trip; `DDSONIC_SDKCONTRACT_STAGE=base` stages the unpatched base instead, where the two race tests fail under the race detector, and each of the four mechanism probes fails on its marked assertion (S2: an in-flight request is still pending after its connection was replaced; S5: a request whose context had already ended is written, registers the key service, and waits for a busy one; S7: a request cancelled during a held write keeps its record; S13: cancelled callers do not return while the service's first subscription waits behind a reconnect). The runner reports, for each probe, whether it was red with its marker, and whether any package failed to build. It is diagnostic red only, never a pass, and the patch-0002 tests and the lock probe are not compiled there; patch 0003's contract is, and what it reports there is diagnostic too. It fails, and never skips, when a prerequisite is missing: the pinned Go, cgo with the codec libraries (mpg123, FLAC, Vorbis), the race detector, or a module in the offline module source. That source is a module download cache holding the archives (`.zip`, `.mod`, `.info`) of every module the repository selects, of upstream go-librespot v0.9.1, and of `golang.org/x/tools` v0.50.0, `golang.org/x/mod` v0.41.0 and `golang.org/x/sync` v0.23.0, which the symbols gate's module builds from (fetched once with `go mod download` in `tools/sdkgate`). A build or a test does not put the upstream SDK archive there, since `go.mod` replaces it with the tracked tree: it is fetched once with `go mod download github.com/devgianlu/go-librespot@v0.9.1` in a scratch module, or carried in the release cache. No extracted copy of the SDK outside the runner's private cache is needed, by the gate or by its own self-tests.

It took about 32 seconds on the development machine (32 cores) on 2026-10-13 with eighteen tests, and about 50 seconds on 2026-10-14 with sixty, the symbols gate and the two mutations (and about the same with sixty-eight): much of it is compiling the SDK from an empty build cache, and one test waits out the SDK's own 15-second key window. With eighty-one tests, the three negative controls and the composed and stock stages, one run on 2026-10-16 took about 5 minutes 21 seconds on the same machine. It is unverified on macOS: the macOS CI workflow does not run it.

When go-librespot is bumped, see [upstream.md](upstream.md#bumping-go-librespot).

### Owed by the next candidate's live and platform acceptance

Recorded here so that none of it is waived by silence. Each is a check on the real candidate, by hand or on the real service, that no scripted case covers:

- The browser opens by itself for the Spotify sign-in, and the sign-in address's link works in Kitty, in Ghostty and through tmux (owner, 2026-10-12).
- LIVE-SPOT-001 again, in a fresh scratch home.
- Real librespot behaviour that the tests reach only through stand-ins: playback recovery after a stream is refused (the silent playback rebuild), a long track that keeps playing across a sign-in, and the teardown of a replaced session.
- **MP3 memory growth (owner, 2026-10-13; a release decision depends on it).** ddsonic does not close a track's decoder when the track ends, by a policy older than this work, and go-librespot's MP3 decoder is released only by being closed, so each MP3 track played is expected to leave its decoder in memory. During long-playback acceptance, on each required platform where practical, measure: the process's memory and native resources across many MP3 tracks played one after another; whether they grow with every track without coming back; roughly what one track costs; and whether a long session degrades noticeably. The result goes to the owner for an explicit decision: a small cost is documented as a 1.0 limitation with a fix after 1.0; a material or unbounded one is fixed before 1.0. This is tracked separately from the sign-in work and is not waived by it.
- **Vorbis decoder retention (owner, 2026-10-13; a release decision depends on it).** When go-librespot has already returned a Vorbis stream but ddsonic never accepts it, because the open is cancelled or superseded or its session is replaced, the pinned SDK could not, when this item was set, safely complete the intended decoder cleanup, so that decoder's native memory and resources could remain retained. The cause was a defect in go-librespot v0.9.1's `vorbis.Decoder.Close`, which could abort the process, so ddsonic did not call it. That is now history: the local replacement carries patch `0004` (#168, the backport of upstream's fixed teardown order), and ddsonic closes such a decoder ([upstream.md](upstream.md); the current close paths are under [Decoder items: corrections](#decoder-items-corrections-2026-11-10)). The owner accepted this as a 1.0 limitation on condition that it is measured; passing functional tests say nothing about its cost, and acceptability is not inferred from them. Measure it together with the MP3 measurement above, on each required platform where practical: the growth of the process's memory and native resources across many repeated affected Vorbis opens (opens cancelled or superseded after the stream was returned, and opens whose session a sign-in replaced); whether the retention grows monotonically; roughly what one such event costs; whether repeated cancellation or session replacement degrades the program meaningfully; and whether the platforms differ materially. The result goes to the owner. Release rule: if the cost is small enough for realistic 1.0 use, it is documented as a known 1.0 limitation and a remediation item stays for after 1.0; if it is material or operationally significant, **release progression stops** and the matter goes back to the owner for a remediation decision before 1.0. Not a security waiver.
- The release decision does not wait for an answer.

## Artifact identity

A release run tests **the binary extracted from the draft release's archive**, and refuses to start otherwise. It computes the archive's and the binary's checksums itself, and requires all of this to agree exactly:

- the archive's SHA-256 is the one `SHA256SUMS` lists for it, and the archive is the one named for that version and this platform;
- the archive holds a **release manifest**, `RELEASE-MANIFEST.json`, beside the binary. The release build writes it (`packaging/release.sh`): the product's name, the version, the exact source commit, the platform (`goos`, `goarch`), the Go version and the binary's SHA-256. **Every field is required.** The manifest must name ddsonic, the expected version, the expected commit, the platform the archive is named for, and the checksum of the binary that is actually in the archive; and its platform and Go version must be the ones the binary's own build information gives. The Go version is the release's: it need not be the Go that runs the harness, and it is recorded;
- **the binary itself** reports the version and the source commit it was built from: `ddsonic --version` prints `ddsonic version v1.0.0-rc.4 (commit <40 hex digits>)` in a release build. Both must be the expected ones.

So **the expected release commit, the manifest's commit and the binary's own commit are one and the same,** each read from a different place. The release build makes that mean something: it resolves the source to a commit ID once, before it copies anything, and archives, compiles, embeds and records that same ID, so a branch that moves during the build cannot put one commit's ID on another commit's code. A local tag of that version is one more witness: if the checkout has one it must not contradict them, and if it has none, nothing is concluded from that.

If the manifest is missing or unreadable, or anything disagrees, the run does not start and **nothing is tested in its place.** There is no fallback to a local build "of the same source".

Recorded for every run: the three commits, the archive's checksum, the binary's checksum, the expected and the reported version, the harness revision (the checkout's commit, marked when it has uncommitted changes), the case catalog's checksum, whether network isolation was established, the OS, kernel and terminal, and the versions of Go, tmux and ffmpeg.

The lifecycle around it is in [releasing.md](releasing.md): the tag and the workflow fix the candidate, acceptance runs on the draft's archive, and the summary is committed to the release record afterwards. A tag is never moved and a candidate never rebuilt; a failed candidate is abandoned and the fix ships as the next number.

## The gate

Three separate judgements. None can stand in for another.

| | Values | Who decides |
|---|---|---|
| **Execution** | `pass`, `fail`, `blocked`, `not run`, `not applicable` | What happened when the case was run |
| **Severity** | `BLOCKER`, `HIGH`, `MEDIUM`, `LOW`, `NIT` | Triage, for a case that did not pass |
| **Disposition** | `fix`, `accepted waiver`, `defer`, `investigate` | Triage |

Rules, for a release-gating case:

- Only `pass` is a pass. A result is never edited or triaged into one.
- **An environment limitation never passes.** A case that could not be run is `blocked`, with the reason beside it; a skipped scripted case is reported as `blocked`. A limitation is a note beside a result that did not pass. A result recorded as `pass` *with* an environment limitation is not a pass anywhere: it becomes `blocked` in the results that are stored, in the totals and in the summary, with what was recorded kept as its detail, and the invalid record blocks publication by itself, whatever the case is then triaged as.
- **Each scripted case runs in a test process of its own,** so the process's exit is a signal about that case and nothing else. A reported failure is a failure. A reported pass is a pass only if its process also ended successfully; if it did not (a `TestMain`, a crash, a cleanup or harness that exits), the case is `blocked`, with what the test reported kept beside it. Another case's failure can neither hide such a failure nor be laid at a passing case's door.
- **`not applicable` is the catalog's to grant, never a result's.** A case may be recorded `not applicable` only where the catalog says so for the candidate's release or platform (`inapplicable`), with a reason, and only with another required case named as supplying the coverage. **That case must have been executed to a verdict** for this candidate: a pass, or a failure, which the gate then judges like any other. One that was not run, was blocked, or does not apply itself supplies no coverage, whatever its triage. Today no case has such an entry: every case applies, and in particular **no Spotify or YouTube Music case can be set aside as not applicable for rc.4.**
- **Hand-recorded results are bound to the candidate, exactly.** The file names the candidate it was recorded on: its version, source commit, archive checksum and binary checksum, each to the character (a version in another case, a checksum in capitals or an abbreviated commit is not the candidate). If any is missing or differs, the whole file is refused. Each result says who executed it and when; a time that cannot be read, or is later than the moment of the run by any margin, is refused. How old a result may be is not judged: that policy is not configured.
- Every case that did not pass needs a severity and a disposition.
- **BLOCKER and HIGH block publication.**
- **An unfixed MEDIUM needs the owner's written waiver.** Only the owner approves a waiver. A contributor may propose a severity and write the rationale; it does not approve.
- LOW and NIT do not block.
- **`investigate` cannot remain at publication,** at any severity.
- A case with no result is `not run`.

Triage is its own file, given with `--triage`:

```yaml
triage:
  - case_id: UI-001
    severity: MEDIUM
    disposition: accepted waiver
    rationale: The note is cut off only below 60 columns.
    waiver:
      approved_by: DaphnisDuck
      date: 2026-10-12
      reference: where the owner's written approval can be read
```

A waiver without the accepted `approved_by` value, a date and a reference is not a waiver. The validator accepts exactly one `approved_by` value: the owner's attribution, `DaphnisDuck`, spelled exactly, with no other case, spacing or form (the `WaiverApprover` constant in `acceptance/gate.go`). A waiver approved by anyone else is refused without repeating the value it names. Records made before this rule keep their original values unchanged; they are replayed with the validator of the release they were recorded for, not with this one. *How* the approval is given and recorded (the owner's own line in the release record, or a quoted message) has not been decided; until it is, the reference must lead to the owner's own words.

## Using earlier evidence

Sound earlier evidence can spare the owner a repeat observation. It never becomes a result on a candidate it was not recorded on. The rules above stay as they are: [artifact identity](#artifact-identity) still binds every release run to the draft's archive, and [hand-recorded results](#the-gate) still name the exact candidate.

- **What is never done.** A result recorded on an RC, a preview or a tester build is not put into this candidate's `--manual` file, and it is not rewritten with this candidate's version, commit or checksums. No pass is written for a case that was not executed on this candidate. In this candidate's run, such a case is `not run`, and the run reports it that way. The tooling does not reuse earlier results (see [Open decisions](#open-decisions)).
- **When an earlier result can support this candidate.** The release record must show that nothing the observation depends on has changed since the result was recorded: the relevant implementation, the environment and platform, the dependencies, and the packaging or artifact equivalence. A source difference limited to tests or docs, with identical production code and packaging, is the usual case. The record names the earlier candidate's identity and the result, the basis of equivalence, and where the evidence is.
- **How it maps to the gate.** The case did not run on this candidate, so its result stays `not run`; it is triaged like any other case that did not pass, in the `--triage` file (`acceptance/gate.go`). Its severity is the residual risk of publishing without the repeat observation, judged from the shown equivalence, the specific earlier evidence and what that evidence leaves uncovered. The `rationale` names those three. The release record (the release issue, or the version's record under `releases/` where one exists) keeps the same rationale and the reference to the owner's disposition.
  - LOW or NIT: `defer` where the rationale justifies it.
  - MEDIUM: `accepted waiver`, with the `waiver` fields as above.
  - HIGH or BLOCKER: no disposition lets it publish. A fresh result on this candidate resolves it before publication.

  A failure or an unresolved risk is never given a lower severity so that earlier evidence can stand in for it. The run's result files stay bound to this candidate, and the harness's exit and history stay as they were. [v1.2.0](releases/v1.2.0.md)'s nonzero run and its owner decision are that release's record, not a standing route around the gate. Nothing is waived by silence.
- **When a fresh result is required.** When anything the observation depends on changed; when the earlier result was partial, blocked or carried a limitation; when a rule binds the check to the real artifacts (artifact identity, the scripted cases on the extracted binary, a mandatory check on the published files, such as #121's notices check); when an exception was given for one build only (it does not carry to a later build); or when no authorized disposition exists. Then the case runs on this candidate, or goes to the owner for a decision.
- **Asking the owner.** Ask only for the human evidence the release decision still requires, each gap with what it lacks. Do not ask for an observation again solely because the artifact is new: where equivalence is shown, propose carrying the earlier result forward to the owner instead. Earlier failures, blocked runs, partial results and deferrals stay visible in the record.
- **Daily driving.** Using a preview or tester in normal listening is useful exposure and a source of findings. It is not a case result. A finding from it is reported and triaged like any other; a case it touches still needs a formal result or an owner disposition.

## Private testers

A private tester is a ready-to-run build the owner can try without setup. It is for previews and for the human cases of a candidate. It stays private, and its bundle is not published.

- **A versioned, self-contained bundle per platform.** Its name says what it holds (the version or preview name, the platform). It carries the archive and its checksum file, a launcher, a short plain-text note of what changed and the platform's limits, and, where the owner's normal library is unavailable, the listening library below.
- **Verified identity.** Before handoff, check the archive against its checksum, unpack the qualified executable, and check its SHA-256 against the manifest and its `--version` (version and source commit). Check them again after installation and on launch. For a candidate, these are the values the [hand-recorded results](acceptance/human.md#recording-what-you-find) name; a preview from a [dry run](releasing.md#a-dry-run-on-your-machine) is not the candidate.
- **One familiar command: `try-ddsonic`.** It installs the staged build into its own versioned location and launches it with the tester's profile. The production install and earlier testers stay as they are and keep working.
- **Persistent, isolated state.** The tester has its own home with `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_CACHE_HOME` and `XDG_STATE_HOME` inside it and `DDSONIC_CONFIG_DIR` unset, on a short path (the IPC socket's path has a limit; [files.md](files.md)). It persists across launches. On Linux, it is not run beside an everyday ddsonic, since both would claim the same MPRIS name. Seeding from the owner's setup is read-only and limited to what is safe to copy. Provider credentials, tokens and sessions are never copied; a live provider check signs in inside the tester.
- **Real music, ready on launch.** On a tester without the owner's normal library (isolated, macOS, a VM), the private `ddsonic-listening` library is staged with the tester, configured and indexed before handoff, and checked to be playable when ddsonic first launches ([Human listening acceptance](../../AGENTS.md#human-listening-acceptance)). Tones and synthetic waveforms are for automated tests and narrow diagnostic controls only.
- **Light checks.** A development preview defaults to daily use and organic feedback. A short plain-text check, Vim-friendly and with no tallying for the owner, is added only for a named evidence gap. Formal coverage is consolidated at release, on the candidate.

The Linux and physical-Mac testers used for v2.0.0-rc.2 follow this pattern. That Mac tester still used tones for some tasks; real music ready to play is a requirement of every tester since [#387](https://github.com/DaphnisDuck/ddsonic/pull/387).

## Evidence

Two things come out of a run.

**The summary** is short and goes into the release record (`docs/ddsonic/releases/<tag>.md`): what was tested, totals per execution result, each lane's cases, every case that did not pass with its severity and disposition in separate columns, what was not applicable, waivers, the gate's answer with its reasons, and the evidence bundle's name and checksum.

**The evidence bundle** is the raw material, and it stays out of git:

- the structured results, the identity, the gate's reasons, the catalog as it was;
- every scripted case's captures: the screen, standard error, the player's log, the remote state;
- the full test output of each lane;
- the manual results and the triage file, if given.

Before it is sealed, every file is **redacted**: the home directory, the user and host names, and credentials in the forms they ordinarily take: a password, token, secret or cookie as a JSON, TOML or YAML value, under a bare or a quoted key, whether the value is a quoted string, a TOML string in triple quotes over several lines, a YAML block scalar, a list or an object (a list of cookies, each a name and a value); `Authorization`, `Cookie` and API-key headers; bearer and basic schemes; `user:password@` in a URL; tokens among a URL's query parameters; session cookies by name. Each form is read to its real end, by that format's rules: an escaped quote does not close a string, a TOML multi-line string may close on four or five quotes, YAML doubles an apostrophe inside single quotes, a block scalar's header may carry a comment, and a list or mapping written under a secret key belongs to it. A YAML value is read whole: a plain scalar with all its words and the indented lines that continue it; an anchor or tag before a value of any form; a quoted scalar or a flow list to its real closing quote or bracket, on whatever line and at whatever indentation that is; and a value that starts under a comment line. Inside a list or object, a comment is a comment: a bracket, brace or quote in it is not counted, and strings are skipped by their own rules, a TOML multi-line string to the end of its closing run of three, four or five quotes. Where a comment may start is the format's own rule, and the key's separator says which format it is: after `key =` (TOML) a `#` always starts one, straight after a value too; after `key:` (YAML) it needs a space, a line start or a delimiter before it, and inside a word it is part of the word. Text that is itself a YAML mapping is redacted by the YAML parser's own account of where each value lies, before the rules for text are applied to it. Where a value's end cannot be told for certain (a quote that never closes), everything that could still belong to it is removed. JSON is redacted as JSON: every string in it is redacted in its own right, so a credential inside a JSON string is found, and the file stays valid JSON. And `go test -json` gives every printed line an event of its own, so a value over several lines arrives in pieces: each test's output is put back together, redacted as the one text it was, and dealt back to its events, line for line. Where that cannot be done safely, the first event carries all of the redacted text and the rest are emptied. Then it is packed into one archive, and the archive's SHA-256 is written beside it and into the summary, so the evidence a decision rested on can be shown unaltered.

**One redaction policy covers everything a run persists or prints.** The summary quotes what failed, so every field it shows is redacted whole, as it was recorded, before it is shortened to fit a line (shortening first would cut the end off a long credential and leave nothing to recognise), and the finished text once more, before it is written beside the archive or printed. Redaction is by pattern: it is a safeguard, and no reason to paste a secret into a result.

It is kept in `~/.local/share/ddsonic/acceptance/`, a private folder in ddsonic's data directory: durable, and not `/tmp`. `--evidence-dir` names another place; a temporary directory or a path inside the repository is refused, and so is a symbolic link that leads into either, in the directory or anywhere above it.

## Open decisions

These are the owner's, and the tooling does not make them. Where one is needed and missing, the tooling takes the strictest reading.

| Decision | Until it is made |
|---|---|
| How old live evidence may be and still be reused | No reuse |
| Test accounts, and whether any are created | None are created; see [acceptance/live.md](acceptance/live.md) |
| Which changes to a real account a test may make | None; LIVE-SPOT-005 is not to be run |
| How the owner's waiver approval is recorded | The reference must lead to the owner's own words |

## Known gaps

Areas with no case at all. Listed so that their absence is a decision and not an oversight.

- Setup (`ddsonic setup`): fresh, rerun, interrupted.
- Upgrade from 0.10: an existing config and catalog.
- Degraded states beyond a failed sync: unwritable config, data or cache; a corrupt catalog.
- Spotify playlists (order, repeats, a change that keeps the count), Liked Songs and Artists as scripted transitions. Only saved albums are scripted.
- In the binary lane, the cached library after a restart, a failed sync's recovery and a level's note wrapping. Their cases (SYNC-001, SYNC-002, UI-001) drove YouTube Music's fake and went with it. The go lane's Spotify cases still cover the sync semantics; `general/presentation` has no case.
- Local Artists and Genres; only Albums is scripted.
- Artwork, lyrics, the queue's own keys, the EQ.
- Terminal sizes other than 150×30, 80×30 and 80×14.
- macOS. The scripted cases need Linux's network namespaces and are blocked elsewhere.
- CI. The binary lane runs locally; it is not in the workflows.

## Decoder items: corrections (2026-11-10)

The two decoder items under [Owed by the next candidate's live and platform acceptance](#owed-by-the-next-candidates-live-and-platform-acceptance) stay as the owner set them on 2026-10-13, and what they ask to be measured is still owed; the Vorbis measurement is extended below (owner, 2026-11-10). Two of their statements of fact are corrected here:

- **MP3.** "ddsonic does not close a track's decoder when the track ends" is out of date for Spotify's MP3 and FLAC decoders. In v1.0.0 and on `main` they are closed on every path: a stream that was never accepted when it is disposed of (`releaseDecoder` in `external/spotify/playback_ddsonic.go`), an accepted one when its streamer closes (`spotifyStreamer.Close` in `external/spotify/streamer.go`). The measurement shows whether that holds on a real candidate.
- **MP3 on Local.** Local MP3 files are decoded in pure Go (`github.com/gopxl/beep/v2/mp3`, through `player/decode.go`), not by go-librespot's MP3 decoder, which uses mpg123. A Local MP3 run is a different path and cannot stand in for the Spotify MP3 measurement; that one needs Spotify tracks delivered as MP3.
- **Vorbis.** Historical, as corrected on 2026-11-10: the retention was not limited to streams that were never accepted. Before #168 ddsonic closed no Spotify Vorbis decoder, accepted or not (`releaseDecoder`, and `spotifyStreamer.Close`, which closed only MP3 and FLAC), so every opened Vorbis decoder stayed retained until the program exited; v1.0.0 and every build before #168 behave that way. About 141 KiB per open was observed with a test fixture and the host's libvorbis; that is not an established cost for every platform, and it was not measured on a release binary. Current, with SDK patch `0004` (`patches/go-librespot/0004-vorbis-teardown-order.patch`, the backport of upstream go-librespot 522adcae8d65974352ed8c3f9c8676c33642e6aa's teardown order; [upstream.md](upstream.md#the-local-go-librespot-replacement)): ddsonic closes a Spotify Vorbis decoder like MP3 and FLAC, on two paths, once each: a stream that was never accepted when it is disposed of (`releaseDecoder` in `external/spotify/playback_ddsonic.go`), an accepted one when its streamer closes, after its I/O is cancelled and under the streamer's lock (`spotifyStreamer.Close` in `external/spotify/streamer.go`). The close is safe only with patch `0004`. Real-decoder tests cover both paths; they are not a measurement, and the measurement below is still owed and shows whether the retention is gone on a real candidate.
- **Vorbis measurement, extended (owner, 2026-11-10). OWED, not run.** The owed Vorbis measurement above now also covers ordinary played and manually skipped Spotify Vorbis tracks. Its original obligation (cancelled, superseded and replaced opens) and the release rule stay as written. The owner runs it on the candidate:
  - Arms, each in a fresh process, with Spotify tracks served as Ogg Vorbis: (a) opens cancelled, superseded or replaced: rapid `n`/`p`, and sign-out and sign-in during playback (rapid skips usually finish their opens, so the sign-ins carry most of this arm; this arm meets the original obligation only if the run establishes that such opens actually occurred, and otherwise that obligation stays OWED); (b) tracks played through; (c) tracks skipped by hand (`ddsonic next` a few seconds into each).
  - Counts: sample each arm at N = 0, 20, 40 and 80 tracks started, taken from the commands issued and the queue position. That is not a count of decoder opens: there is no decoder counter in the tree, and preloads and discarded opens are not counted.
  - Each sample: pause playback for about 5 minutes (at least two GC cycles in the trace), then read `grep -E 'VmRSS|RssAnon|VmHWM' /proc/<pid>/status`. Start ddsonic as `GODEBUG=gctrace=1 ddsonic 2> gctrace.log`; the trace helps interpret RSS growth alongside changes in the Go live heap (read the last GC before each sample).
  - Report, per arm, RssAnon, VmHWM, VmRSS and the Go live heap at each N, and the slope of RssAnon in KiB per track started (not per decoder open): a trend, not a pass or fail.
  - About 141 KiB per open (a test fixture, the host's libvorbis) is investigative context only, not an acceptance threshold for the release binary. Material or unbounded growth stays subject to the existing release gate (the release rule in the Vorbis item above) and a separate owner decision.
  - Spotify MP3 must be tested through Spotify, with tracks Spotify serves as MP3, never with Local files.
  - **BLOCKED until the codec a track opened can be verified.** `v1.1.0-test.4` and earlier expose no supported way to verify the opened codec: go-librespot picks the file whose bitrate is nearest the preferred one, not by codec, and on a tie the first file listed wins (at the default 320 kbps, an Ogg Vorbis 320 and an MP3 320 file tie) (`selectBestMediaFormat` in `third_party/go-librespot/player/format.go`); ddsonic gives the SDK a `NullLogger`, so the choice is not logged; and the release binary links libvorbis and mpg123 statically and is stripped (`-s -w`), so neither `/proc/<pid>/maps` nor a breakpoint by symbol shows which decoder ran. A track's identity does not settle it. From `7309f2b` ([#179](https://github.com/DaphnisDuck/ddsonic/pull/179); `v1.1.0-test.5`), ddsonic itself writes a Debug-level log line (`--log-level debug`) with the codec and format of each Spotify stream an open gets, and another when an unaccepted stream is discarded; the SDK still logs nothing. That is instrumentation only, not a measurement, an acceptance or an exception, and these measurements stay BLOCKED and OWED. Until a verification method exists, the three arms and the Spotify MP3 measurement are not decoder measurements: a run made anyway is recorded as a process memory trend with the codec unknown.
- **Owner exception for `v1.1.0-test.5` only (owner, 2026-11-16; [#156, comment 6938244775](https://github.com/DaphnisDuck/ddsonic/issues/156#issuecomment-6938244775)).** The Spotify MP3 measurement and the Vorbis measurement's three arms and original obligation remain OWED, not PASS, and none has been measured on any candidate. The owner adopted a candidate-specific exception to proceed without them for `v1.1.0-test.5` (source `7309f2bd7e137c5183b991701377ef3aec67ef63`, binary SHA-256 `9793dbedcb941ecefb9ae38bc2d7b189ca00f141e03dcb3ccd7b74a08dea305a`) on the owner's Linux workstation only, accepting a memory and native-resource risk that is unquantified. It is not a measurement, not a finding that the cost is small, and not a security waiver, and the release rule in the Vorbis item above is unchanged. It does not apply automatically to any later build, the tagged v1.1.0 artifacts or another platform (macOS included); each needs a separate review and an explicit owner decision. The owed measurements stay tracked on [#168](https://github.com/DaphnisDuck/ddsonic/issues/168).

## Changing the basis of the evidence

A case, its runner, a fixture, a semantics row and the harness are what a result means. Changing any of them changes what was proved:

- it is reviewed like any other change;
- it shows in the summary as a different catalog checksum and harness revision;
- a change that turns a failing case green is a change of expectation. It is reported as one, with its reason, and is not the candidate passing.
