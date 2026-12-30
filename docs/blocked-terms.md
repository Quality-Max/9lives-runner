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

It works on open, closed and merged pull requests, and only when started from
`main`.

## When a run refuses to pass

Both workflows refuse to pass when the secret is missing, the pull request data
is incomplete or for another number, a commit cannot be read, there are no
commits to check, or the fetched commit is not the head that the data names.
The last one happens when someone pushes between the event and the fetch. That
push starts its own run, so check the newest run rather than rerunning the old
one. Errors are fixed text and leave out git output and pull request text.

A passing run names the pull request and the commit it checked.

## What it does not search

- Earlier versions of the title and description, comments and reviews.
- The commit message written at merge, and commit author names.
- Lines that one commit adds and a later commit in the same pull request removes.
- The contents of binary files. Their paths are checked.

If a recheck finds a term in a merged pull request, the text is already public,
so decide separately how to remove it.
