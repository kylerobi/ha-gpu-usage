# Working on this repository

Home Assistant custom integration (`custom_components/gpu_usage/`) with one usage sensor per GPU, and the agent (`agent/`, Go) that runs on Linux, Windows and Mac computers and reports to it. Needs Home Assistant 2026.12 or newer. See README.md for setup and behaviour.

- The agent posts JSON to a local-only webhook. `hub.py` checks and stores the reports, `sensor.py` shows them. The two are updated separately, so a report must keep working with older and newer versions of the other side.
- The answer to a report has the integration's version, and older agents update to it from this repository's releases (`agent/update.go`). The file names in `scripts/build.sh` and `releaseFile` must match, and renaming them breaks updates for installed agents.
- The webhook address works like a password: keep it out of logs and error messages.
- Usage is the GPU's busiest engine on every system. A GPU that can't be read is `null`, never 0.
- `gpu_linux.go`, `gpu_windows.go` and `gpu_darwin.go` read the GPUs. The parsing lives in files that build everywhere, so `go test .` covers it on any system. Run `go vet .` with `GOOS` set to `linux`, `windows` and `darwin`.
- **Actions > Agent check** runs the agent on real Windows and Mac machines. It only runs by hand, because those minutes cost more in private repositories.
- Everything in this repository is for its users: neutral wording, no personal details, and made-up computers in screenshots.
- The version is in `manifest.json`, and `scripts/build.sh` gives the agent the same one. `scripts/publish.sh` updates it and attaches the agent to the release, so don't change it by hand.

## Betas

- Pushing to the `beta` branch publishes a GitHub pre-release, numbered as the next patch version plus the commit count, such as `0.1.1b24`. People get betas by choosing **Include pre-releases** for the integration in Home Assistant's Marketplace. Ask the maintainer before pushing `beta`.
- Open the pull request into `main` once the maintainer says the beta works. Changes that only touch docs can go straight to a pull request.

## Releases

- Ask the maintainer before every release, then run it from the latest `main`:
  `gh api -X POST repos/kylerobi/ha-gpu-usage/actions/workflows/publish.yml/dispatches -f ref=main -f 'inputs[release_version]=X.Y.Z' -f 'inputs[changelog]=What changed, for people updating'`
  (or Actions > Publish > Run workflow on `main`).
- Versions below 1.0.0 are early versions, published as normal releases so they can be installed. When 1.0.0 is published, the workflow marks every 0.x release as a pre-release. It repeats that check on every later publish.
- A version can't be reused. If a release goes wrong, publish the next one.

## Changelogs

Written for people deciding whether to update: what changed, in plain words. Left blank, it lists the commits that changed `custom_components/` or `agent/`. A commit can carry its own text in a `Changelog: ...` line; `Changelog: none` leaves it out.
