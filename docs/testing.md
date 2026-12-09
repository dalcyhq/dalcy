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

## CI

Both the `test` and `lint` jobs overlay the pinned tests first, so the test code stays linted.
The `.github/actions/private-tests` action gets a token limited to dalcy-test from a GitHub App.
It needs the `DALCY_TEST_APP_ID` variable and the `DALCY_TEST_APP_PRIVATE_KEY` secret.
Pull requests from forks cannot read private tests, so CI fails them with an error.
