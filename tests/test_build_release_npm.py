import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]


class BuildReleaseNpmTests(unittest.TestCase):
    def setUp(self):
        fixtures = ROOT / ".cache/test-fixtures"
        fixtures.mkdir(parents=True, exist_ok=True)
        self.directory = Path(tempfile.mkdtemp(prefix="release npm-", dir=fixtures))
        self.addCleanup(shutil.rmtree, self.directory)
        self.root = self.directory / "checkout with spaces"
        (self.root / "bin").mkdir(parents=True)
        self.script = self.root / "bin/build-release-npm"
        shutil.copy2(ROOT / "bin/build-release-npm", self.script)
        manifests = self.root / "tools/release/npm"
        manifests.mkdir(parents=True)
        (manifests / "package.json").write_text('{"name":"release-test","dependencies":{}}')
        (manifests / "package-lock.json").write_text('{"lockfileVersion":3}')
        self.installed = self.root / "pi-agent/npm/node_modules/private-file"
        self.installed.parent.mkdir(parents=True)
        self.installed.write_text("existing amd64 dependencies must stay untouched")
        (self.root / "pi-agent/npm/.npmrc").write_text("FAKE PRIVATE SENTINEL")
        self.tools = self.directory / "tools"
        self.tools.mkdir()
        self.log = self.directory / "docker-calls"
        docker = self.tools / "docker"
        docker.write_text('''#!/usr/bin/env python3
import json, os, subprocess, sys
from pathlib import Path
with Path(os.environ["RELEASE_NPM_TEST_LOG"]).open("a") as log:
    log.write(json.dumps(sys.argv[1:]) + "\\n")
if os.environ.get("RELEASE_NPM_TEST_DOCKER_FAIL"):
    sys.exit(19)
# Execute the real container shell and tar stream; only Docker and npm are stubs.
os.environ["RELEASE_NPM_TEST_CPU"] = sys.argv[sys.argv.index("--platform") + 1].split("/")[1]
sys.exit(subprocess.call(["/bin/sh", "-ec", sys.argv[-1]]))
''')
        docker.chmod(0o755)
        npm = self.tools / "npm"
        npm.write_text('''#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
assert sys.argv[1:] == ["ci", "--include=optional"]
assert sorted(p.name for p in Path.cwd().iterdir()) == ["package-lock.json", "package.json"]
if os.environ.get("RELEASE_NPM_TEST_INSTALL_FAIL"):
    print("test npm install failed", file=sys.stderr)
    sys.exit(7)
package = Path("node_modules/native")
package.mkdir(parents=True)
(package / "package.json").write_text(json.dumps({"name":"native", "cpu":[os.environ["RELEASE_NPM_TEST_CPU"]]}))
Path("node_modules/.bin").mkdir()
Path("node_modules/.bin/native").symlink_to("../native/package.json")
print("test npm installation output")
''')
        npm.chmod(0o755)
        self.env = {**os.environ, "PATH": str(self.tools) + os.pathsep + os.environ["PATH"],
                    "RELEASE_NPM_TEST_LOG": str(self.log), "TMPDIR": str(self.directory)}

    def launch(self, *args, env=None):
        return subprocess.run([str(self.script), *args], cwd=self.directory,
                              env={**self.env, **(env or {})}, capture_output=True,
                              text=True, timeout=10)

    def test_prepares_each_target_with_only_manifests_and_preserves_existing_tree(self):
        for arch in ("amd64", "arm64"):
            with self.subTest(arch=arch):
                result = self.launch("--release", "v2", "--arch", arch)
                self.assertEqual(result.returncode, 0, result.stderr)
                output = Path(result.stdout.strip())
                self.assertEqual(output.parent, self.root / ".cache/release-npm")
                self.assertTrue(output.name.startswith(f"linux-{arch}."))
                package = json.loads((output / "node_modules/native/package.json").read_text())
                self.assertEqual(package["cpu"], [arch])
                self.assertEqual(os.readlink(output / "node_modules/.bin/native"), "../native/package.json")
                self.assertIn("test npm installation output", result.stderr)
                self.assertNotIn("FAKE PRIVATE SENTINEL", "".join(p.read_text() for p in output.glob("*.json")))
                call = json.loads(self.log.read_text().splitlines()[-1])
                self.assertEqual(call[call.index("--platform") + 1], f"linux/{arch}")
                self.assertIn(f"pissbox:release-v2-{arch}", call)
                self.assertIn("--rm", call)
                self.assertIn("--pull=never", call)
                self.assertFalse(any(arg.startswith(("--mount", "--volume")) for arg in call))
        self.assertEqual(self.installed.read_text(), "existing amd64 dependencies must stay untouched")

    def test_install_and_docker_failures_remove_only_new_incomplete_outputs(self):
        cache = self.root / ".cache/release-npm"
        cache.mkdir(parents=True)
        previous = cache / "previous-success"
        previous.mkdir()
        (previous / "keep").write_text("keep")
        for failure in ("RELEASE_NPM_TEST_INSTALL_FAIL", "RELEASE_NPM_TEST_DOCKER_FAIL"):
            with self.subTest(failure=failure):
                result = self.launch("--release", "v2", "--arch", "arm64", env={failure: "1"})
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(result.stdout, "")
                self.assertEqual(list(cache.iterdir()), [previous])
                self.assertTrue(self.installed.is_file())

    def test_help_and_invalid_arguments_do_not_run_docker(self):
        for args in (("--help",), ("--release", "v2", "-h")):
            result = self.launch(*args)
            self.assertEqual(result.returncode, 0, result.stderr)
        for args in ((), ("--release",), ("--arch", "--release"),
                     ("--release", "../bad", "--arch", "arm64"),
                     ("--release", "v2", "--arch", "x64"), ("--unknown",)):
            with self.subTest(args=args):
                self.assertNotEqual(self.launch(*args).returncode, 0)
        self.assertFalse(self.log.exists())
        self.assertFalse((self.root / ".cache/release-npm").exists())

    def test_tracked_release_dependencies_cover_configured_npm_packages(self):
        manifest = json.loads((ROOT / "tools/release/npm/package.json").read_text())
        lock = json.loads((ROOT / "tools/release/npm/package-lock.json").read_text())
        self.assertEqual(manifest["dependencies"], lock["packages"][""]["dependencies"])
        for profile in ("co", "go"):
            settings = json.loads((ROOT / f"pi-agent/settings-{profile}.json").read_text())
            for package in settings["packages"]:
                if isinstance(package, str) and package.startswith("npm:"):
                    self.assertIn(package.removeprefix("npm:"), manifest["dependencies"])

    def test_missing_manifest_fails_before_docker(self):
        (self.root / "tools/release/npm/package-lock.json").unlink()
        result = self.launch("--release", "v2", "--arch", "arm64")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("missing npm manifest", result.stderr)
        self.assertFalse(self.log.exists())


if __name__ == "__main__":
    unittest.main()
