"""Exercise the public Go installer without network access or global installs."""

import hashlib
import os
import subprocess
import sys
import tarfile
from pathlib import Path

import pytest

SCRIPT = Path(__file__).with_name("9l.run.sh")


def executable(path, content):
    path.write_text(content)
    path.chmod(0o755)


@pytest.fixture
def installer(tmp_path):
    assets = tmp_path / "assets"
    assets.mkdir()
    commands = tmp_path / "commands"
    commands.mkdir()
    temporary = tmp_path / "temporary"
    temporary.mkdir()
    destination = tmp_path / "Go tools's bin"
    requests = tmp_path / "requests"
    executable(
        commands / "uname",
        '#!/bin/sh\ncase "$1" in -s) echo "$INSTALLER_TEST_OS";; -m) echo "$INSTALLER_TEST_ARCH";; esac\n',
    )
    executable(
        commands / "curl",
        f"#!{sys.executable}\n"
        "import os, pathlib, shutil, sys\n"
        "args = sys.argv[1:]\n"
        "url = args[args.index('-o') - 1]\n"
        "with open(os.environ['INSTALLER_TEST_REQUESTS'], 'a') as log: log.write(url + '\\n')\n"
        "if url == 'https://github.com/Quality-Max/9lives-runner/releases/latest':\n"
        "    latest = os.environ.get('INSTALLER_TEST_LATEST')\n"
        "    if not latest: sys.exit(22)\n"
        "    sys.stdout.write(latest); sys.exit(0)\n"
        "assert url.startswith('https://github.com/Quality-Max/9lives-runner/releases/download/v0.1.1/')\n"
        "shutil.copyfile(pathlib.Path(os.environ['INSTALLER_TEST_ASSETS']) / url.rsplit('/', 1)[1], "
        "args[args.index('-o') + 1])\n",
    )
    environment = {
        **os.environ,
        "PATH": f"{commands}{os.pathsep}{os.environ['PATH']}",
        "TMPDIR": str(temporary),
        "NINELIVES_VERSION": "v0.1.1",
        "NINELIVES_INSTALL_DIR": str(destination),
        "INSTALLER_TEST_OS": "Darwin",
        "INSTALLER_TEST_ARCH": "arm64",
        "INSTALLER_TEST_ASSETS": str(assets),
        "INSTALLER_TEST_REQUESTS": str(requests),
    }

    def package(bundle="9l-darwin-arm64", missing=None, version="0.1.1"):
        source = tmp_path / bundle
        source.mkdir()
        executable(source / "9l", f"#!/bin/sh\nprintf '9l {version} (Go runner)\\n'\n")
        (source / "LICENSE").write_text("Apache-2.0 fixture\n")
        (source / "NOTICE").write_text("Release notice fixture\n")
        (source / "THIRD-PARTY-NOTICES.txt").write_text("Go dependency notices fixture\n")
        archive = assets / f"{bundle}.tar.gz"
        with tarfile.open(archive, "w:gz") as tar:
            for artifact in source.iterdir():
                if artifact.name != missing:
                    tar.add(artifact, arcname=f"{bundle}/{artifact.name}")
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        (assets / "SHA256SUMS").write_text(f"{digest}  {archive.name}\n")
        return source

    def run():
        return subprocess.run(["sh", str(SCRIPT)], env=environment, capture_output=True, text=True, timeout=30, check=False)

    return package, run, environment, destination, assets, requests, temporary


def own(destination, binary):
    executable(destination / "9l", binary)
    (destination / ".9l-installer.sha256").write_text(hashlib.sha256((destination / "9l").read_bytes()).hexdigest() + "\n")


@pytest.mark.parametrize(
    ("system", "architecture", "bundle"),
    [
        ("Darwin", "arm64", "9l-darwin-arm64"),
        ("Darwin", "x86_64", "9l-darwin-amd64"),
        ("Linux", "aarch64", "9l-linux-arm64"),
        ("Linux", "x86_64", "9l-linux-amd64"),
    ],
)
def test_installs_verified_platform_and_prints_usable_path(installer, system, architecture, bundle):
    package, run, environment, destination, _, requests, temporary = installer
    environment.update(INSTALLER_TEST_OS=system, INSTALLER_TEST_ARCH=architecture)
    source = package(bundle)
    result = run()
    assert result.returncode == 0, result.stderr
    assert requests.read_text().splitlines() == [
        f"https://github.com/Quality-Max/9lives-runner/releases/download/v0.1.1/{bundle}.tar.gz",
        "https://github.com/Quality-Max/9lives-runner/releases/download/v0.1.1/SHA256SUMS",
    ]
    for artifact in ("9l", "LICENSE", "NOTICE", "THIRD-PARTY-NOTICES.txt"):
        assert (destination / artifact).read_bytes() == (source / artifact).read_bytes()
    assert sorted(path.name for path in destination.iterdir()) == [".9l-installer.sha256", "9l", "LICENSE", "NOTICE", "THIRD-PARTY-NOTICES.txt"]
    assert os.access(destination / "9l", os.X_OK)
    path_line = next(line.strip() for line in result.stdout.splitlines() if line.strip().startswith("export PATH="))
    selected = subprocess.run(
        ["sh", "-c", path_line + "; command -v 9l; 9l --version"],
        env=environment,
        capture_output=True,
        text=True,
        timeout=10,
        check=False,
    )
    assert selected.returncode == 0, selected.stderr
    assert selected.stdout.splitlines() == [str(destination / "9l"), "9l 0.1.1 (Go runner)"]
    assert list(temporary.iterdir()) == []
    assert not list(destination.glob(".9l-install.*"))


@pytest.mark.parametrize("checksum", ["mismatch", "missing", "duplicate"])
def test_bad_checksums_never_install_or_replace_a_binary(installer, checksum):
    package, run, _, destination, assets, _, temporary = installer
    package()
    destination.mkdir()
    original = "#!/bin/sh\necho '9l 0.0.0 (Go runner)'\n"
    own(destination, original)
    manifest = assets / "SHA256SUMS"
    if checksum == "mismatch":
        manifest.write_text("0" * 64 + "  9l-darwin-arm64.tar.gz\n")
    elif checksum == "missing":
        manifest.write_text("0" * 64 + "  unrelated.tar.gz\n")
    else:
        manifest.write_text(manifest.read_text() * 2)
    result = run()
    assert result.returncode != 0
    assert "checksum" in result.stderr
    assert (destination / "9l").read_text() == original
    assert sorted(path.name for path in destination.iterdir()) == [".9l-installer.sha256", "9l"]
    assert list(temporary.iterdir()) == []


@pytest.mark.parametrize("missing", ["NOTICE", "THIRD-PARTY-NOTICES.txt"])
def test_missing_release_artifact_never_installs(installer, missing):
    package, run, _, destination, _, _, temporary = installer
    package(missing=missing)
    result = run()
    assert result.returncode != 0
    assert f"missing a regular {missing}" in result.stderr
    assert not destination.exists()
    assert list(temporary.iterdir()) == []


def test_wrong_release_identity_preserves_existing_go_binary(installer):
    package, run, _, destination, _, _, temporary = installer
    package(version="0.1.0")
    destination.mkdir()
    original = "#!/bin/sh\necho '9l 0.0.0 (Go runner)'\n"
    own(destination, original)
    result = run()
    assert result.returncode != 0
    assert "version does not match" in result.stderr
    assert (destination / "9l").read_text() == original
    assert list(temporary.iterdir()) == []


@pytest.mark.parametrize("symlink", [False, True])
def test_preserves_python_executable_and_symlinks(installer, symlink):
    _, run, _, destination, assets, requests, _ = installer
    destination.mkdir()
    python_cli = assets / "python-cli"
    original = "#!/bin/sh\necho '9lives 0.2.1'\n"
    executable(python_cli, original)
    if symlink:
        (destination / "9l").symlink_to(python_cli)
    else:
        executable(destination / "9l", original)
    result = run()
    assert result.returncode != 0
    assert "choose a separate NINELIVES_INSTALL_DIR" in result.stderr
    assert python_cli.read_text() == original
    assert (destination / "9l").read_text() == original
    assert (destination / "9l").is_symlink() == symlink
    assert not requests.exists()


def test_can_update_its_existing_go_binary(installer):
    package, run, _, destination, _, _, _ = installer
    source = package()
    destination.mkdir()
    own(destination, "#!/bin/sh\necho '9l 0.0.0 (Go runner)'\n")
    assert run().returncode == 0
    assert (destination / "9l").read_bytes() == (source / "9l").read_bytes()


@pytest.mark.parametrize(
    ("key", "value"),
    [
        ("INSTALLER_TEST_OS", "Windows_NT"),
        ("INSTALLER_TEST_ARCH", "riscv64"),
        ("NINELIVES_VERSION", "v0x1x1"),
        ("NINELIVES_VERSION", "v0.1.1\nextra-line"),
        ("NINELIVES_VERSION", "../../main"),
        ("NINELIVES_INSTALL_DIR", "relative/bin"),
    ],
)
def test_rejects_unsupported_targets_before_download(installer, key, value):
    _, run, environment, _, _, requests, _ = installer
    environment[key] = value
    assert run().returncode != 0
    assert not requests.exists()


@pytest.mark.parametrize("legal", ["LICENSE", "NOTICE", "THIRD-PARTY-NOTICES.txt"])
@pytest.mark.parametrize("kind", ["file-symlink", "directory-symlink", "directory"])
def test_legal_file_destinations_never_redirect_writes(installer, legal, kind):
    package, run, _, destination, assets, requests, _ = installer
    package()
    destination.mkdir()
    outside = assets / "outside"
    outside.mkdir()
    victim = outside / "victim.txt"
    victim.write_text("unrelated file\n")
    if kind == "file-symlink":
        (destination / legal).symlink_to(victim)
    elif kind == "directory-symlink":
        (destination / legal).symlink_to(outside)
    else:
        (destination / legal).mkdir()
    result = run()
    assert result.returncode != 0
    assert f"destination {legal} is not a regular file" in result.stderr
    assert victim.read_text() == "unrelated file\n"
    assert sorted(path.name for path in outside.iterdir()) == ["victim.txt"]
    assert not (destination / "9l").exists()
    assert not requests.exists()


def test_update_replaces_regular_legal_files(installer):
    package, run, _, destination, _, _, _ = installer
    source = package()
    destination.mkdir()
    own(destination, "#!/bin/sh\necho '9l 0.0.0 (Go runner)'\n")
    for legal in ("LICENSE", "NOTICE", "THIRD-PARTY-NOTICES.txt"):
        (destination / legal).write_text("previous release\n")
    result = run()
    assert result.returncode == 0, result.stderr
    for artifact in ("9l", "LICENSE", "NOTICE", "THIRD-PARTY-NOTICES.txt"):
        assert (destination / artifact).read_bytes() == (source / artifact).read_bytes()
    assert not list(destination.glob(".9l-install.*"))


LATEST = "https://github.com/Quality-Max/9lives-runner/releases/latest"


@pytest.mark.parametrize("final_name", ["9lives-runner", "9lives"])
def test_without_a_pinned_version_installs_the_latest_release(installer, final_name):
    package, run, environment, destination, _, requests, _ = installer
    package()
    del environment["NINELIVES_VERSION"]
    environment["INSTALLER_TEST_LATEST"] = f"https://github.com/Quality-Max/{final_name}/releases/tag/v0.1.1"
    result = run()
    assert result.returncode == 0, result.stderr
    assert "downloading Go runner v0.1.1" in result.stderr
    assert (destination / "9l").exists()
    assert requests.read_text().splitlines() == [
        LATEST,
        "https://github.com/Quality-Max/9lives-runner/releases/download/v0.1.1/9l-darwin-arm64.tar.gz",
        "https://github.com/Quality-Max/9lives-runner/releases/download/v0.1.1/SHA256SUMS",
    ]
    assert "https://docs.9lives.run/docs/quickstart" in result.stdout


def test_a_pinned_version_skips_the_latest_lookup(installer):
    package, run, _, destination, _, requests, _ = installer
    package()
    result = run()
    assert result.returncode == 0, result.stderr
    assert LATEST not in requests.read_text()


@pytest.mark.parametrize(
    "latest",
    [
        "https://example.invalid/Quality-Max/9lives-runner/releases/tag/v0.1.1",
        "https://github.com/Other/9lives-runner/releases/tag/v0.1.1",
        "https://github.com/Quality-Max/9lives-python/releases/tag/v0.1.1",
        "https://github.com/Quality-Max/9lives/releases/tag/v0.1.1-beta.1",
        "https://github.com/Quality-Max/9lives/releases/tag/v0.1.1?query",
        "https://github.com/Quality-Max/9lives/releases/tag/v0.1.1#fragment",
        "https://github.com/Other/9lives/releases/tag/v0.1.1",
        "https://github.com/Quality-Max/9lives/releases/tag/v0.1.1/other",
        "https://github.com/Quality-Max/9lives-runner/releases",
        "https://github.com/Quality-Max/9lives-runner/releases/tag/v0.1.1-rc.1",
        "https://github.com/Quality-Max/9lives-runner/releases/tag/v0.1.1/../../main",
        "https://github.com/Quality-Max/9lives-runner/releases/tag/",
    ],
)
def test_an_unexpected_latest_release_never_downloads(installer, latest):
    package, run, environment, destination, _, requests, _ = installer
    package()
    del environment["NINELIVES_VERSION"]
    environment["INSTALLER_TEST_LATEST"] = latest
    result = run()
    assert result.returncode != 0
    assert "NINELIVES_VERSION" in result.stderr or "stable tag" in result.stderr
    assert requests.read_text().splitlines() == [LATEST]
    assert not (destination / "9l").exists()


def test_a_failed_latest_lookup_names_the_pin(installer):
    package, run, environment, destination, _, requests, _ = installer
    package()
    del environment["NINELIVES_VERSION"]
    result = run()
    assert result.returncode != 0
    assert "could not find the latest release; set NINELIVES_VERSION" in result.stderr
    assert requests.read_text().splitlines() == [LATEST]
    assert not (destination / "9l").exists()


def test_failed_download_has_a_clear_error(installer):
    _, run, _, destination, _, _, temporary = installer
    result = run()
    assert result.returncode != 0
    assert "could not download 9l-darwin-arm64.tar.gz" in result.stderr
    assert not destination.exists()
    assert list(temporary.iterdir()) == []


def test_rejects_archive_symlink_even_with_valid_checksum(installer):
    package, run, _, destination, assets, _, temporary = installer
    source = package()
    archive = assets / "9l-darwin-arm64.tar.gz"
    (source / "9l").unlink()
    (source / "9l").symlink_to("/bin/sh")
    with tarfile.open(archive, "w:gz") as tar:
        tar.add(source, arcname=source.name)
    (assets / "SHA256SUMS").write_text(hashlib.sha256(archive.read_bytes()).hexdigest() + f"  {archive.name}\n")
    result = run()
    assert result.returncode != 0
    assert "unsafe release archive member" in result.stderr
    assert not destination.exists()
    assert list(temporary.iterdir()) == []
