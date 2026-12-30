# Blocked terms check

The [Blocked terms workflow](../.github/workflows/blocked-terms.yml) fails a
pull request whose branch name, title, description, commit messages, added or
renamed file paths, or added lines contain a term from the `BLOCKED_TERMS`
secret. It reports where a match is and never the term.

It runs on `pull_request_target`, so `main` supplies the workflow and script and
fork pull requests are covered. The pull request is fetched as data. Its code
is never checked out or executed. GitHub blocks this event on public
repositories by default, so a repository Actions policy must allow it for this
workflow file.

## Make it required

A run that fails to start leaves no check on the pull request. Only a required
status check turns that into a blocked merge. In the ruleset for `main`, add
the status check `Blocked terms` with GitHub Actions as its source.

Require it only after the workflow with that job name is on `main` and has
reported once. A pull request that was already open needs a new push or an
edit to its title or description to report under that name.

Do not require `Blocked terms recheck`. It never runs on a pull request.

## Recheck a missed pull request

Run the [recheck workflow](../.github/workflows/blocked-terms-recheck.yml)
once for each pull request that merged without the check:

```sh
gh workflow run blocked-terms-recheck.yml --ref main -f pull_request=364
```

It works on open, closed and merged pull requests. It refuses to pass when it
is started from another branch, the secret is missing, the fetched commit is
not the pull request's head, or there are no commits to check. A passing run
names the pull request and the commit it checked.

The recheck reads the current title and description. It does not read earlier
versions of them, comments, or the commit message written at merge. Binary
file contents are not searched. If it finds a term in a merged pull request,
the text is already public, so decide separately how to remove it.
