# Testing

Dalcy's tests live in the private `dalcyhq/dalcy-test` repository, apart from the core.
This checkout holds no `*_test.go` files, and `.gitignore` ignores `*_test.go` and `testdata/`.
Without the tests, `go build ./...` passes and `go test ./...` reports no test files.

## Run the tests locally

`.github/private-tests-ref` pins the dalcy-test revision that CI uses.
From the dalcy checkout, clone dalcy-test, check out the pinned revision and extract its files over the checkout:

```sh
gh repo clone dalcyhq/dalcy-test .tmp/dalcy-test
git -C .tmp/dalcy-test checkout --detach "$(cat .github/private-tests-ref)"
git -C .tmp/dalcy-test archive HEAD | tar -x --exclude=README.md -C .
```

Extraction overwrites existing files at the same paths, except that the dalcy-test `README.md` is skipped.

Do not run `go mod tidy` without the overlay. Nothing else imports testify, so tidy drops it from `go.mod`.
Run the overlay commands first.

## Change a test

1. Edit the tests in a dalcy-test worktree and push them to a branch there.
2. Fast-forward dalcy-test `main` to that branch, so the revision survives the branch being deleted.
3. Put the new `main` revision in `.github/private-tests-ref` in the dalcy change.

## Real and fake ffmpeg

Most tests run dalcy against a fake ffmpeg and ffprobe that record each call and give canned answers, so they check the
commands dalcy builds and what it does with the answers. The tests that need real ffmpeg (decoded frames and sound, and
what ffmpeg measures) build only with `-tags ffmpeg` and skip under `-short`:

```sh
go test -race -short ./...      # fake only
go test -tags ffmpeg ./...      # everything, with ffmpeg 9.1 or newer on PATH or in DALCY_FFMPEG
```

The fake cannot show what a real file or container does: seeking, a frame size that changes, chunks joined into one
file, stream start times, or what ffprobe reports. The tests that check those stay on real ffmpeg. They are listed in
`realContainerGuards` in `cmd/dalcy/real_ffmpeg_test.go`, and a test fails if one of them is missing or uses the
fake. To move one to the fake, first name the real test that takes its place in that list.

## CI

The `test` job runs `go test -race -short ./...`. The `test-ffmpeg` job installs the pinned FFmpeg and runs
`go test -tags ffmpeg ./...` without `-race`, with `-json`; its log shows the package lines, the failed tests' output
and the 20 slowest top-level tests, passed or failed. Both jobs and `lint` overlay the pinned tests first, so the
test code stays linted.

The `.github/actions/private-tests` action gets a token limited to dalcy-test from a GitHub App.
It needs the `DALCY_TEST_APP_ID` variable and the `DALCY_TEST_APP_PRIVATE_KEY` secret.
Pull requests from forks cannot read private tests, so CI fails them with an error.
