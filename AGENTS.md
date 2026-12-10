# AGENTS.md

Read [CONTRIBUTING.md](CONTRIBUTING.md) first. It has the code structure, the code conventions, the
commit message rules, how to credit an agent as a co-author, how to add changelog entries in
[changelog.d](changelog.d/README.md) and how releases are prepared. In addition:

- End each commit message with a `Co-Authored-By:` trailer that names you and your model.
- If the pre-commit hooks are not installed, run `go fmt ./...`, `make check`, `make test` and
  `scripts/check-changelog.sh` before committing.
- After an intended output change, run `go test ./internal -update` and read the diff of the golden
  files before committing them.
- Only commit messages and pull request descriptions tell history: what was broken, why it changed,
  and measurements. Code comments, test comments and changelog entries describe the current behaviour.
