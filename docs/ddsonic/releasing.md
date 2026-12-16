# Releasing ddsonic

ddsonic's release build is Linux x86-64, from the pinned environment in `packaging/Dockerfile`. v1.1.0, v1.2.0 and v2.0.0 also have a provisional macOS ARM64 file set, and v1.0.0 has an exception for one ([Versioning](#versioning)), built on an Apple Silicon Mac with `packaging/darwin-arm64`: the archive, its SBOM, its third-party notices and an archive of its build sources, checked by their own `SHA256SUMS-darwin-arm64` ([macos-arm64-validation.md](macos-arm64-validation.md)). The executable is GPL-3.0 (it links go-librespot); ddsonic's source is MIT.

## What a release holds

| File | What it is |
| --- | --- |
| `ddsonic-<version>-linux-amd64.tar.gz` | The `ddsonic` binary, `LICENSE`, `LICENSE-GPL-3.0`, `THIRD_PARTY_NOTICES`, `README.md` with every image it shows by `<img src="…">`, at the same paths (today `assets/branding/ddsonic-logo-horizontal.png` and `docs/ddsonic/images/library.png`), `CHANGELOG.md`, and `share/`: the launcher entry (`applications/ddsonic.desktop`) and the icons (`icons/hicolor/<size>/apps/ddsonic.png`) |
| `ddsonic-<version>-source.tar.gz` | The complete corresponding source: ddsonic at the tag (with the modified go-librespot in `third_party/go-librespot`, its patches and its provenance), every Go dependency (`vendor/`), the codec libraries' sources (`native/`) and the build scripts (`packaging/`) |
| `ddsonic-<version>-THIRD_PARTY_NOTICES.txt` | The notices, also inside both archives |
| `ddsonic-<version>-sbom.cdx.json` | A CycloneDX SBOM: Go modules, the Go toolchain, native libraries |
| `SHA256SUMS` | Checksums of the four files above; the build attestation covers the same files |

## How the binary is built

- **Toolchain:** Go 1.27.5, from an image pinned by digest.
- **Codecs:** FLAC, Vorbis and Ogg from one Debian 12 snapshot and mpg123 from a checksummed source archive, all linked statically, so the binary doesn't depend on the codec versions of the machine it runs on.
- **Dynamic:** ALSA and glibc. Debian 12 sets the baseline, glibc 2.36. Tested on Arch and Debian 13.
- **Reproducible:** two builds of the same commit in this image give the same bytes, and the source archive rebuilds to the same binary with no network.

`THIRD_PARTY_NOTICES` and the SBOM are generated from the built binary (`go version -m`), so they list what ships. A dependency with no license file stops the build until `packaging/notices.sh` (and, for macOS, `packaging/darwin-arm64/notices.sh`) has a note for it; today that is `xlab/vorbis-go` only. Its pinned module archive (`v0.0.0-20210911202351-b5b85f1ec645`) contains no license file. Its author has since confirmed MIT and published an [MIT `LICENSE`](https://github.com/xlab/vorbis-go/blob/master/LICENSE) upstream, in commit `7a1a42804d4d9f8eb7466be0b953c18069c6c271` (2026-10-30), whose parent is the pinned revision; the owner recorded this as resolved, not an open risk ([#118, comment 6726561511](https://github.com/DaphnisDuck/ddsonic/issues/118#issuecomment-6726561511)). That file is tracked byte for byte as `third_party/xlab-vorbis-go.LICENSE` (git blob `b9335eae8756516afada25a3220d3f541cd02f3e`); both notices scripts check its SHA-256 and reproduce it, with a note that the MIT license covers xlab's generated Go bindings, not Xiph.Org's libvorbis and libogg (BSD-3-Clause, reproduced separately) nor the copies of Xiph.Org's C headers inside the module. No network is used, and a different `xlab/vorbis-go` version stops the build until its note is reviewed. Notices published before this change, v1.1.0's included (the files whose SHA-256s [its record](releases/v1.1.0.md#artifacts) lists), were generated from the earlier note: they say the module ships no license file, call that a gap, and do not carry the MIT text. Published files are not changed.

go-librespot ships modified: `go.mod` replaces it with the tracked tree `third_party/go-librespot` ([upstream.md](upstream.md#the-local-go-librespot-replacement)), which the source archive carries with `patches/go-librespot/` and `third_party/go-librespot.provenance`. The notices name it as modified, with its upstream base and that base's Go module checksum, each patch in order with its SHA-256, and the modified tree's hash, and take its license from that tree; the SBOM gives it no package URL of its own and records upstream v0.9.1 as its ancestor and the patches as its pedigree. dhowden/tag ships modified the same way, from `third_party/dhowden-tag` with `patches/dhowden-tag/` and `third_party/dhowden-tag.provenance` ([upstream.md](upstream.md#the-local-dhowdentag-replacement)), and is named in the notices and the SBOM the same way. Any other replacement, a replacement `vendor/modules.txt` does not record, or a patch that is not the one the provenance records stops the build.

## Cutting a release

One checklist, from preparation to parking. The release's coordinator starts it when release preparation starts and records each item as applicable, complete, pending or owner-deferred, with its evidence, in the existing release record: the release issue, or the version's record (`docs/ddsonic/releases/<tag>.md`) where the release has one. Not every release has a version Markdown file. It adds no gate: every rule it points to stays where it is, and where this list and a linked rule differ, the rule wins. Size the work to the release, and let risk and the existing mandatory checks take precedence over size. A patch release normally needs focused confirmation of the fix and the surfaces it exposes. A minor release adds coverage of the changed features and how they integrate. A major release typically needs broad, consolidated coverage. Tagging, publication, waivers and deferrals stay the owner's.

The candidate is the draft release itself. The tag and the Release workflow produce the draft. Acceptance runs on **the binary extracted from the draft's archive** (`acceptance run --archive … --sums … --version … --source-sha …`), then the live and human runbooks, and the draft is published only when the gate is met. The tag is not moved and the candidate is not rebuilt: a local build of the same source is not the candidate. The archive says what it is: it carries `RELEASE-MANIFEST.json` (version, source commit, the binary's SHA-256), and the release binary's `--version` names its source commit. Acceptance requires the commit you give it, the manifest's and the binary's to be the same, and stops if any is missing or differs ([Artifact identity](acceptance.md#artifact-identity)). A candidate that fails is abandoned, and the fix ships as the next number. From `v1.0.0-rc.4` on, the human acceptance checklist is executed against the candidate and its findings triaged before it is published ([release-plan.md](release-plan.md#rc-audit-and-release-gate)); the checklist is now [Release Acceptance](acceptance.md).

**1. Scope and baseline**

- [ ] Version (per [Versioning](#versioning)), supported platforms and each platform's evidence gaps; feature freeze declared by the owner; every milestone issue completed, deferred by the owner, or carrying an approved obligation that blocks publication.
- [ ] The baseline: the source commit and tree, and the previous release it is compared with. The owner decisions the release needs are listed.

**2. Review and correct**

- [ ] [Specialist assessment](#specialist-assessment), as selected for this release, with each skill's verified version, its exact baseline and the disposition of each finding.
- [ ] Substantive corrections integrated with normal independent review. Where warranted, one house-style and cosmetic pass after the substantive engineering.
- [ ] The affected integration rechecked, and the candidate commit frozen with required CI green (`go`, `sdk-contract`, CodeQL) and the applicable native evidence. The macOS workflow is evidence, not a substitute for macOS acceptance.

**3. Prepare publication**

- [ ] Advisories and dependencies checked. The source tree and public copy checked early for licenses, notices and corresponding source as in [How the binary is built](#how-the-binary-is-built), and for attribution and privacy as in [Before anything is made public](#before-anything-is-made-public). The built files are checked on the draft in step 4.
- [ ] `CHANGELOG.md` has a section for the version (`## [1.0.0]`). A candidate (`v1.0.0-rc.2`) uses the section of the version it leads to. `packaging/notes.sh v<version>` prints that section, and the Release workflow stops without one. The release notes come from it.
- [ ] The public copy is ready for the release: the README, the [install guide](install.md), the [upgrade guide](upgrading.md) where the release changes config or commands, the supported platforms as they will ship, the manual page, links and screenshots. The README stays evergreen: it does not say which release is current, and points to the Latest release, the Releases page and the install guide; it links the upgrade guide when the release changes config or commands. The install guide holds each platform's checked install steps and is updated when a release's file names or file set change. The official channels are GitHub Releases and [ddsonic.app](https://ddsonic.app); building from source is documented separately in the install guide. The AUR package stays deferred ([#34](https://github.com/DaphnisDuck/ddsonic/issues/34)), and an upstream tldr page is authorized separately ([#315](https://github.com/DaphnisDuck/ddsonic/issues/315)); record their status, not a change to them.
- [ ] Every image the README shows by `<img src="…">` ships inside the release archives, so its screenshot is an owner-approved capture from synthetic or cleared media, checked under [Before anything is made public](#before-anything-is-made-public) together with its embedded metadata; if it shows an earlier version than the release, the README says which. The website and demo preview is verified, or the decision to keep the current media is recorded.
- [ ] **Rendered copy review before publication.** Read the rendered README, install and upgrade pages, release notes and website preview against the intended release, as the public will see them. Wording that would go stale stays evergreen. Links that work only once the release is live (Latest, download names) land in the order the owner approved for this release, and are checked live in step 6.

**4. Tag, build and qualify the draft**

- [ ] The tag is the owner's. Switch the repository's tag ruleset off (Settings → Rules → Rulesets), tag the frozen commit, push that one tag (`git push origin v1.0.0`) with an owner credential, and switch the ruleset back on. The ruleset refuses every new, moved or deleted tag, so that cliamp's tags can never reach ddsonic's repository by accident: a tag push runs the workflow of the tagged commit, and cliamp's would publish cliamp releases here. Locally, cliamp's tags live under `refs/upstream-tags/` for the same reason; see [upstream.md](upstream.md).
- [ ] The Release workflow (actions pinned by commit) builds the files, installs the archive in a fresh Debian 13 container, attests the build, and creates a **draft** release. A tag with a hyphen is marked as a prerelease. Where the release includes a macOS ARM64 file set, it is built from the same tag with `packaging/darwin-arm64`, and its release states where and how it was built ([macos-arm64-validation.md](macos-arm64-validation.md)).
- [ ] For each platform's files: the archive against its checksum file; the manifest; the extracted binary's SHA-256 and its `--version` (version and source commit); the install; and the platform's actual provenance and signing status (for example, a hosted build attestation, or a physical-Mac build with its recorded checksums and ad-hoc signing), stated as it is.
- [ ] The artifact-bound qualification on the draft: the scripted cases on the extracted binary ([Running it](acceptance.md#running-it)), then the manual, live and human cases, under [the gate](acceptance.md#the-gate) unchanged, including what [acceptance.md](acceptance.md#owed-by-the-next-candidates-live-and-platform-acceptance) records as owed. The coordinator does the machine-verifiable checks and prepares the fixtures and a [private tester](acceptance.md#private-testers). The owner is asked only for the named gaps only a person can close, such as real-music listening, live provider behaviour or physical device routing.
- [ ] **Draft attribution and privacy, before publication.** The checks of [Before anything is made public](#before-anything-is-made-public) and the license, notice, SBOM and corresponding-source requirements of [How the binary is built](#how-the-binary-is-built), applied to the draft itself: each platform's built file set, its SBOM, licenses and notices, the corresponding source archive, the binary and the paths embedded in it, and the staged release page and notes. This applies the existing checks to the real files; it adds no gate.
- [ ] Earlier evidence is used only as [Using earlier evidence](acceptance.md#using-earlier-evidence) says: as supporting evidence where equivalence is shown, never relabeled as a result on this candidate, and with the owner's written disposition where the gate needs one. Historical failures, blocked runs and deferrals stay visible in the record.

**5. Publish**

- [ ] The owner authorizes publication, checks the draft and publishes it by hand, and authorizes any website deployment and announcement.

**6. Public readback**

The coordinator does both readbacks and records which public revision of each page was read.

- [ ] The release: Latest is the new release; the published files download anonymously by their published names and verify with the published checksums and verification set (attestations where the platform has them); the supported platforms are stated as shipped.
- [ ] The public copy, against the live Latest release: the rendered README, install and upgrade pages and their media on `main`, and the live website. Stale copy is corrected before parking, through normal review. Note any material screenshot or demo deferral in the release record.

**7. Park**

- [ ] The acceptance summary committed into the release record.
- [ ] Issues, the milestone and pull requests reconciled; the milestone closed once its approved dispositions leave nothing open.
- [ ] The stable tag, the expected protected `main` and tree, the tag ruleset back on, and a clean canonical checkout aligned with the remote; an approved post-release descendant of the tag recorded where there is one.
- [ ] Branches and worktrees reconciled, keeping unique evidence and unmerged work.
- [ ] A short receipt in the release record: the artifact identities, the public readback, exceptions, pending items and the parking state.

### Before anything is made public

These checks are mandatory before a release, a source archive or the repository is made public. The privacy audit was done on 2026-11-05 (its status is below).

- **Privacy:** check for personal names, usernames, email addresses, machine hostnames, home-directory paths and private account or device identifiers in the public source and docs, the release pages, the generated SBOM and notices, the source archive, and the paths embedded in the binary. Exposure in Git history is a separate question: history is not rewritten without the owner's approval. Status (2026-11-05): a read-only audit of these places and of the public Git history found no live secret and no urgent exposure, and the owner accepted what it found (catalog R-09). The earlier note (2026-10-19) that the audit was blocked by a platform denial no longer applies; what that denial was is unverified.
- **Retired development process** (2026-11-28): the earlier AI-agent development instructions, orchestration tooling and methodology docs were removed from the repository; their history stays in Git. Not a check.

## A dry run on your machine

```sh
docker build -t ddsonic-build -f packaging/Dockerfile packaging
mkdir -p dist
docker run --rm -v "$PWD":/src:ro -v "$PWD/dist":/out ddsonic-build \
    /src/packaging/release.sh v1.1.0-test.1 "$(git log -1 --format=%ct)"
```

This builds the committed tree (`HEAD`); `dist/` is ignored by git. The files are owned by root, as Docker wrote them. Uncommitted work is built only from a commit that holds all of it, passed as the third argument; `git stash create` leaves untracked files out.

## Moving a pin

Change it in `packaging/Dockerfile` (the Go image digest, `DEBIAN_SNAPSHOT`, the mpg123 version and checksum), keep `mise.toml` and the Go version in `.github/workflows/ci.yml` in step, and cut a new candidate. The macOS arm64 build pins the same mpg123 version and checksum in `packaging/darwin-arm64/codecs.sh`; move both together. `.github/scripts/build-darwin-amd64-codecs.sh` is upstream's unused Intel recipe and is not a release pin.

## GitHub settings the workflows rely on

- **A tag ruleset** on all tags that restricts creations, updates and deletions, with an empty bypass list. It is switched off only while a release tag is pushed. The owner administers these settings in the web UI.
- **The "Deploy to GitHub Pages" workflow stays disabled** (Actions → the workflow → Disable workflow). It was cliamp's and is gone from `main`, but the copies in older tags can be started by hand and have no repository check.
- **Private vulnerability reporting** is on (`SECURITY.md` points to it).

## The rename from ddmus (2026-10-04)

ddsonic was called ddmus up to `v1.0.0-rc.1`. That candidate is history and is never touched: its tag, its release page, its five files (`ddmus-1.0.0-rc.1-…` and `SHA256SUMS`) and its attestation stay as published, under the old name. Everything from the next tag on is `ddsonic-…`.

The repository on GitHub is renamed from `DaphnisDuck/ddmus` to `DaphnisDuck/ddsonic` by the owner, in this order, so that `main` never points at pages that don't exist:

1. Push the rename branch and let CI pass on it, while the repository still has its old name.
2. Rename the repository (Settings → General → Repository name). GitHub then redirects the old web, clone, API and release-download addresses to the new ones.
3. Merge the branch into `main` and push, straight away. Between steps 2 and 3 `main` still says ddmus but every link in it redirects; the other order would leave `main` linking to ddsonic addresses that return 404.
4. Point each clone at the new address: `git remote set-url origin git@github.com:DaphnisDuck/ddsonic.git`.
5. Change the repository's description, which names ddmus.
6. Check what the workflows rely on survived the rename: the tag ruleset is active, private vulnerability reporting is on, the "Deploy to GitHub Pages" workflow is still disabled. Check that the `v1.0.0-rc.1` release page and its downloads open at the new address, and that its attestation still verifies (`gh attestation verify ddmus-1.0.0-rc.1-linux-amd64.tar.gz --repo DaphnisDuck/ddmus`; `SECURITY.md` says which form to use).

Two rules follow from the rename:

- **No tag is pushed between steps 1 and 3.** The Release workflow runs only in the repository it names (`github.repository == 'DaphnisDuck/ddsonic'`): a tag pushed while the name and the check disagree builds nothing and says nothing.
- **No repository named `ddmus` is ever created under `DaphnisDuck`.** A new repository of that name takes the old addresses and ends the redirects, including the ones `v1.0.0-rc.1`'s links rely on.

The AUR package is `ddsonic-bin`. `ddmus-bin` was never pushed to the AUR, so there is nothing to replace there; a `ddmus-bin` built locally from the candidate is removed by hand (`pacman -R ddmus-bin`).

## Versioning

ddsonic follows [Semantic Versioning](https://semver.org/) (owner, 2026-11-03): compatible bug fixes, security fixes and maintenance go in a patch release (x.y.Z), when they are needed; compatible features go in a minor release (x.Y.0); a change that breaks an established compatibility commitment goes in a major release (X.0.0).

- The [Releases](https://github.com/DaphnisDuck/ddsonic/releases) page shows the current stable release. A published release's tag and artifacts are never altered.
- **v1.0.0** has one exception (owner, 2026-11-07; extended 2026-11-08): a new macOS ARM64 file set (its archive, its own checksum file, its SBOM, its third-party notices and an archive of its build sources, checksummed separately from the existing `SHA256SUMS`) may be added to the existing v1.0.0 release while the tag, the source and the existing assets stay unchanged. The exception is narrow (owner, 2026-11-08): it covers only this provisional file set, it is not macOS support, and it waives neither future macOS qualification nor restoring macOS CI ([details](macos-arm64-validation.md#owner-decisions-2026-11-08)). This exception does not itself authorize building, uploading, replacing files, altering existing checksums, or publishing any artifact; separate owner approval remains mandatory before publication.
- **v2.0.0, Radio Duck,** was published as the stable Latest release (owner designation; it was planned as v1.3.0), for Linux x86-64 and, provisionally, macOS ARM64 (Apple Silicon, macOS 13 or later) at once. Its four Linux files were built by the Release workflow and have a build attestation. There was no GitHub-hosted macOS build: the scheduled hosted job for the tag did not get a runner and supplied no artifact, and the macOS ARM64 file set is the accepted build made from the stable tag with `packaging/darwin-arm64` on a verified physical Apple Silicon Mac, with its recorded checksums. It is ad-hoc signed, with no Developer ID signature, notarization or build attestation. There was no new qualification for the release: the owner's physical acceptance of v2.0.0-rc.2 on Apple Silicon carried forward (before it, a local, release-format build of the candidate from a disposable local tag passed all 11 of the owner's physical checks on one Apple Silicon Mac, with the brief old audio on a track change while paused already accepted on [#215](https://github.com/DaphnisDuck/ddsonic/issues/215)), and these owner checks are not a full native qualification. The recorded SSH interactive gap and the native real-FFmpeg and standalone footer deferrals carried forward. **Historical:** this records v2.0.0 as published; a later macOS file set is built from its own tag with `packaging/darwin-arm64`, and its release states where and how it was built.
- **v2.1.0, Provider Expansion,** is planned to follow it (owner designation; it was planned as v1.4.0). The new number does not widen its scope.

A change moves through three separate statuses: development complete (reviewed, and accepted by the owner), integrated (merged into `main`), and released (published as part of a version). Reaching one does not imply the next.

## v1.1.0 release readiness

This consolidates requirements that already exist, with their sources. It adds none. The owner has declared the v1.1.0 feature freeze (release-specific documentation is still allowed); the owner's own acceptance decides each gate, including the scope gate below. Owner-run acceptance records for pre-tag test builds exist on [#156](https://github.com/DaphnisDuck/ddsonic/issues/156); tagging and publication have not started, and nothing here authorizes a tag, a publication or the final release. One integrated candidate is intended, not a campaign of candidates. The procedures, step by step, are in the [v1.1.0 acceptance runbook](releases/v1.1.0-acceptance-runbook.md). **Historical:** v1.1.0 was published; this checklist is kept as its record and does not direct future releases, which follow [Cutting a release](#cutting-a-release).

**Before the tag**

- [ ] **Scope frozen.** Before tagging, every milestone item must be completed, explicitly deferred, or assigned an approved post-tag acceptance obligation that blocks publication. Approved post-tag acceptance obligations, by owner decision ([#156, comment 6962339044](https://github.com/DaphnisDuck/ddsonic/issues/156#issuecomment-6962339044)): #121 (Linux notices) and #88 (Apple Silicon macOS qualification), both below; they stay open and block publication, not the tag. Deferred, by owner decision: #83 (R-12), #90 (release provenance), #135 (channel favorites), #131 (marquee). The umbrellas #27 and #82 and the process cleanup (#30) are not blockers.
- [ ] **`CHANGELOG.md`** has a `## [1.1.0]` section.
- [ ] **Required CI is green** on the frozen commit (`go`, `sdk-contract`, CodeQL). The macOS workflow is evidence, not a substitute for the macOS acceptance below.
- [ ] **Privacy and packaging checks:** [Before anything is made public](#before-anything-is-made-public) for the new public files, the release page, the SBOM, the notices, the source archive and the paths embedded in the binary.
- [ ] **#87**, source-build version: on a real checkout of `main` with tags, `make build` and `./ddsonic --version` report `<highest stable tag>-<N>-g<sha>` (today `v1.0.0-<N>-g<sha>`). Release builds set the version explicitly and are unaffected.

**The candidate** (the tag is the owner's: switch the tag ruleset off in the web UI, push the tag with the owner credential, and switch the ruleset back on; the Release workflow then builds a **draft** release)

- [ ] **Artifacts:** download the draft's archive and `SHA256SUMS`; `sha256sum -c`; `RELEASE-MANIFEST.json`, the binary's `--version` and the expected commit agree.
- [ ] **Linux scripted acceptance** on the binary extracted from that archive, as in [Cutting a release](#cutting-a-release) and [acceptance.md](acceptance.md#running-it): `go run ./acceptance/cmd/acceptance run --archive <archive> --sums SHA256SUMS --version v1.1.0 --source-sha <40-character commit> --manual manual-results.yaml --triage triage.yaml`.
- [ ] **Linux live and human acceptance** (owner, on the owner's Linux workstation), including what [acceptance.md](acceptance.md#owed-by-the-next-candidates-live-and-platform-acceptance) records as owed. The gate rules apply: only `pass` is a pass, BLOCKER and HIGH block publication, an unfixed MEDIUM needs the owner's written waiver, nothing may remain `investigate`.
- [ ] **#121**, Linux notices (mandatory): the generated `THIRD_PARTY_NOTICES`, both inside `ddsonic-<v>-linux-amd64.tar.gz` and as `ddsonic-<v>-THIRD_PARTY_NOTICES.txt`, contain the notice of mpg123's `src/libmpg123/icy2utf8.c` byte for byte. The Docker release image has since run the changed packaging path end to end in an owner-run, local, non-publishing rehearsal (`v1.1.0-test.1` at `4ac92be`, 2026-11-10; [#121, comment 6778401638](https://github.com/DaphnisDuck/ddsonic/issues/121#issuecomment-6778401638)), whose verification reported the notice present and the embedded and standalone copies identical; for the existing `v1.1.0-test.5` artifacts, an owner-run verification found the notice's heading and the two copies identical, which is not a comparison against the upstream source ([#156, comment 6931039266](https://github.com/DaphnisDuck/ddsonic/issues/156#issuecomment-6931039266)). Neither is this check: it still runs, byte for byte, on the real v1.1.0 artifacts, and until it is recorded on #121 it is not satisfied. Compare against the original file in the pinned archive (`native/` of the source archive):

  Run it from the extracted source archive's directory (the one holding `native/`), once for `THIRD_PARTY_NOTICES` taken out of the binary archive and once for the standalone `.txt`, with `"$NOTICES"` set to that file's path:

  ```sh
  sha256sum native/mpg123-1.32.6.tar.bz2   # must equal MPG123_SHA256 in packaging/Dockerfile
  tar -xOjf native/mpg123-1.32.6.tar.bz2 mpg123-1.32.6/src/libmpg123/icy2utf8.c |
      awk '$0 == "/*-" { on = 1; next } on && $0 == " *-" { exit } on' > icy.expected
  python3 -I - "$NOTICES" <<'PY'
  import sys
  SEP = "=" * 80  # the line packaging/notices.sh prints above every section heading
  lines = open(sys.argv[1], "rb").read().decode("utf-8").split("\n")
  exp = open("icy.expected", "rb").read().decode("utf-8").rstrip("\n").split("\n")
  heads = [i for i, l in enumerate(lines) if l == "mpg123: src/libmpg123/icy2utf8.c" and i and lines[i - 1] == SEP]
  def hits(seq): return [k for k in range(len(seq) - len(exp) + 1) if seq[k:k + len(exp)] == exp]
  ok, inside = False, 0
  if exp != [""] and len(heads) == 1:
      end = next((j for j in range(heads[0] + 1, len(lines)) if lines[j] == SEP), len(lines))
      inside = len(hits(lines[heads[0] + 1:end]))
      ok = inside == 1 and len(hits(lines)) == 1 and lines.count("mpg123: src/libmpg123/icy2utf8.c") == 1
  print("expected lines", len(exp), "| headings", len(heads), "| notice in its section", inside, "| notice anywhere", len(hits(lines)), "|", "OK" if ok else "FAIL")
  sys.exit(0 if ok else 1)
  PY
  ```

  Expected: `OK`: a non-empty expected notice, exactly one complete heading line, and exactly one unchanged notice block, at line boundaries, inside that section and nowhere else. Also compare the notice with lines 8 to 24 of the original file.
- [ ] **#88**, Apple Silicon macOS qualification (target: macOS 13 or later on Apple Silicon; Intel is out of scope; signing and notarization are not prerequisites). Criteria 5 to 7 as recorded on #88: one acceptance run on the release candidate using the CI package job's artifacts (checksum, extraction, install, launch, one local file, one radio stream, clean quit); the install text states the signing and Gatekeeper limits accurately (a text check); ddsonic cleans up yt-dlp's processes and temporary files on macOS in real use, as a fail-closed count check inside that run (both counts zero before and after). The owner runs it on the physical Mac. The macOS download-reliability concern stays on #88 and is revisited if the real packaging workflow meets it.
- [ ] **Publication** stays with the owner: check the draft, then publish by hand; commit the acceptance summary into the release record.

## Specialist assessment

Specialists are chosen by risk and distinct expertise, not run as a fixed set. The coordinator recommends the scope and timing in ordinary planning, and the owner can commission more review at any time. Early, focused input where it can avert expensive rework is worth more than a late full sweep; the residual risk of the integrated work decides what the release still needs before its candidate is frozen. A significant minor or major release normally gets an assessment then; a patch release gets one specific to its change; a targeted security assessment may run on its own, independently of the others and of a release. Narrow or omit a lens when its incremental value is low, and say why. Dependency and advisory scans and release qualification are separate from these assessments.

| Lens | Covers | Consider it when the work… | Timing |
| --- | --- | --- | --- |
| **Gold Standard** | Architecture and maintainability, after Matt Pocock's approach | adds or moves a module boundary, a seam or a shared abstraction, or redesigns a subsystem | Early, on the design, then on the integrated result |
| **Ponytail** | Complexity, after Dietrich Gebert's approach | grows code, configuration or options faster than behaviour, or keeps inactive paths | After the substantive engineering, before freeze |
| **Atomic Duck** | Correctness, state, ownership, concurrency and errors, after Cursor Thermos's approach | changes shared state, lifecycles, goroutines, cancellation, persistence or error paths | On the integrated candidate; a second pass only for broad work or work with interactive risk |
| **Duck & Cover** | Credentials and security boundaries, using the Trail of Bits practices that apply to the change | touches credentials, provider sessions, network input, IPC, files written or the release supply chain | Early for a new boundary, and on the candidate |
| **Audiophile Duck** | Audio-engine behaviour | changes decoding, the DSP pipeline, gapless playback, seeking, volume and ReplayGain, or output devices | Early for engine changes, then on the candidate with real recordings |
| **ErgoDuck** | Navigation and interaction | changes screens, keys, wording, queue or menu flows | On a usable build, early enough for corrections to land before freeze |

Each assessment:

- runs in a fresh, independent context, without the implementation conversation;
- names its baseline explicitly (the commits or tags it compares);
- uses only skills whose provenance has been verified;
- is read-only, and reports findings with evidence;
- leaves the disposition of each finding to the owner. Nothing is remediated automatically, and not every finding has to be resolved before release. Corrections go through normal independent review.

It adds no CI job or orchestration, and no paid specialist is used without the owner's authorization.

Why (v1.2.0): the four default specialists of the time (Gold Standard, Ponytail, Atomic Duck, Duck & Cover) returned complementary results on architecture, simplicity, integration and trust boundaries. The four assessments ran in five final sessions, because Atomic Duck ran in two passes; together they used 174,982 output tokens, and their overlap varied. That is why the set is weighed per release rather than run in full every time. **Historical (v2.0.0, Radio Duck; [#330](https://github.com/DaphnisDuck/ddsonic/issues/330)):** five lenses ran in six final passes, two of them Atomic Duck; Duck & Cover had a separate setup attempt that was aborted; ErgoDuck later ran two assessment passes, distinct from the reviews of its corrective pull requests.
