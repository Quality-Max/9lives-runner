# Run Playwright in CI

Start with a Chromium spec that [passes locally](run-existing-project.md). Use a trusted checkout, locked project dependencies, an installed browser and a test environment with controlled data. The example assumes Playwright starts the app through its existing `webServer` configuration.

## Try a complete project

The [ticket shop](../examples/ticket-shop/README.md) runs three Chromium
tests against a local server. Run the same suite in [GitHub Actions](../.github/workflows/ticket-shop.yml)
or copy the shop folder to a GitLab project root with its
[GitLab CI job](../examples/ticket-shop/.gitlab-ci.yml). Both use the same
[Linux setup script](../examples/ticket-shop/ci-linux.sh). The GitLab job
publishes the regular suite as JUnit. The separate fault check requires the
expected test to catch each deliberately broken checkout.

## Produce three reports

Run the following command at the project root. Replace the spec path with your own. The CLI writes machine-readable JSON to standard output, JUnit XML for test reporters and an HTML page for people.

```sh
mkdir -p reports
9l run tests/checkout.spec.ts --attempts 1 --workers 1 \
  --timeout 2m --deadline 5m --format json \
  --junit reports/checkout.xml --view reports/checkout.html \
  > reports/checkout.json
```

Leave the runner’s exit code intact. A failed assertion and a setup error both need attention. Check the [outcome and receipt](read-results.md) to tell them apart. If the test needs an environment variable, forward just its name with `--pass-env BASE_URL`.

## GitHub Actions example

Save this example under `.github/workflows/checkout.yml` in a trusted project. It runs manually on Linux and uses a pinned CLI release. Replace the example spec path before dispatching it. For a project using `--sdk`, keep the CLI and SDK versions aligned.

```yaml
name: Checkout
on: workflow_dispatch
permissions:
  contents: read
jobs:
  test:
    runs-on: ubuntu-24.04
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1
        with:
          persist-credentials: false
      - uses: actions/setup-node@820762786026740c76f36085b0efc47a31fe5020
        with:
          node-version: '24'
      - run: npm ci
      - run: npm exec -- playwright install --with-deps chromium
      - name: Install CLI
        run: |
          curl -fsSL https://9lives.run/install.sh -o "$RUNNER_TEMP/install.sh"
          NINELIVES_VERSION=v0.11.0 sh "$RUNNER_TEMP/install.sh"
          echo "$HOME/.local/share/9lives-runner/bin" >> "$GITHUB_PATH"
      - name: Run checkout
        run: |
          9l --version
          mkdir -p reports
          9l run tests/checkout.spec.ts --attempts 1 --workers 1 \
            --timeout 2m --deadline 5m --format json \
            --junit reports/checkout.xml --view reports/checkout.html \
            > reports/checkout.json
```

This example leaves results on the runner. To retain them, configure a restricted artifact destination in your CI system and run that step even on failure. Review the report contents and retention period before uploading. See [manual downloads and provenance](install.md#prebuilt-cli-releases) for environments that require a verified binary.

## Expand the job

- Use [project settings](cli.md#project-settings) to share timeouts and environment names between local and CI runs.
- Start separate mobile jobs only on hosts with the required [Android](native-android.md) or [iOS](native-ios.md) toolchain. Check the driver before launching the app.
- Compare [exit codes](contracts.md#exit-codes-of-9l-run) and the executed test counts with your plan. Treat missing evidence as unresolved.
