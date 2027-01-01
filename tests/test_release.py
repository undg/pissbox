import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import unittest

from launcher_harness import binary_name, materialize_launcher


ROOT = Path(__file__).resolve().parents[1]


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        fixtures = ROOT / ".cache/test-fixtures"
        fixtures.mkdir(parents=True, exist_ok=True)
        self.directory = Path(tempfile.mkdtemp(prefix="portable release-", dir=fixtures))
        self.addCleanup(shutil.rmtree, self.directory)
        self.root = self.directory / "checkout"
        self.root.mkdir()
        self.script = self.root / "bin/release"
        self.script.parent.mkdir()
        shutil.copy2(ROOT / "bin/release", self.script)
        files = {
            "README.md": "runtime instructions\n",
            "doc/portable-release.md": "portable usage and cleanup\n",
            "host/config/global-schema.json": "{}\n",
            "bin/pissbox": "#!/bin/sh\necho portable\n",
            "sbx-kit/spec.yaml": "sandbox:\n  image: pissbox:local\n",
            "sbx-kit/pi-launcher": "#!/bin/sh\n",
            "sbx-kit/files/home/.pissbox/setup.sh": "#!/bin/sh\n",
            "pi-agent/AGENTS.md": "rules\n",
            "pi-agent/APPEND_SYSTEM.md": "personality\n",
            "pi-agent/extensions/tool.js": "export default () => {};\n",
            "pi-agent/extensions/tool.test.mjs": "throw Error('not runtime');\n",
            "pi-agent/skills/testing/SKILL.md": "test rules\n",
        }
        for name, data in files.items():
            self.put(name, data)
        for profile in ("co", "go"):
            self.put(f"pi-agent/settings-{profile}.json", json.dumps({
                "extensions": ["extensions/tool.js", "extensions/missing.ts"],
                "packages": ["npm:@gotgenes/pi-colgrep"],
            }))
        subprocess.run(["git", "init", "-q", str(self.root)], check=True)
        subprocess.run(["git", "add", "bin", "sbx-kit", "pi-agent", "README.md", "doc", "host"], cwd=self.root, check=True)
        for name in ("auth.json", "trust.json", "settings.json", "sessions/private.json"):
            self.put("pi-agent/" + name, "FAKE PRIVATE SENTINEL")
        self.put("pi-agent/extensions/private.js", "UNTRACKED PRIVATE SENTINEL")
        self.npm = self.directory / "prepared npm"
        self.npm.mkdir()
        (self.npm / "package.json").write_text(json.dumps({"dependencies": {"@gotgenes/pi-colgrep": "2.0.0"}}))
        (self.npm / "package-lock.json").write_text("{}")
        self.package("@gotgenes/pi-colgrep", {"name": "@gotgenes/pi-colgrep", "version": "2.0.0"})
        self.package("native", {"name": "native", "optionalDependencies": {"native-linux-x64-gnu": "1"}})
        self.package("native-linux-x64-gnu", {"name": "native-linux-x64-gnu", "os": ["linux"], "cpu": ["x64"]})
        bins = self.npm / "node_modules/.bin"
        bins.mkdir()
        (bins / "tool").symlink_to("../@gotgenes/pi-colgrep/package.json")
        for host in ("linux", "darwin"):
            for arch in ("amd64", "arm64"):
                for prefix in ("pissbox", "go-bridge"):
                    self.put(f".cache/bin/{prefix}-{host}-{arch}", "#!/bin/sh\n")
        for path in (self.root / ".cache/bin").iterdir():
            path.chmod(0o755)
        (self.root / "bin/pissbox").chmod(0o755)
        self.image()
        self.output = self.directory / "release.tar.gz"

    def put(self, name, data):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(data)
        return path

    def package(self, name, data):
        path = self.npm / "node_modules" / name / "package.json"
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(json.dumps(data))
        return path

    def image(self, arch="amd64", tag=None, config_arch=None):
        path = self.root / f".cache/images/pissbox-release-v1-{arch}.tar"
        path.parent.mkdir(parents=True, exist_ok=True)
        with tarfile.open(path, "w") as archive:
            for name, data in {
                "manifest.json": [{"Config": "config.json", "RepoTags": [tag or f"pissbox:release-v1-{arch}"],
                                   "Layers": ["layer.tar"]}],
                "config.json": {"os": "linux", "architecture": config_arch or arch},
                "layer.tar": {},
            }.items():
                content = json.dumps(data).encode()
                info = tarfile.TarInfo(name)
                info.size = len(content)
                archive.addfile(info, io.BytesIO(content))
        return path

    def launch(self, *extra):
        return subprocess.run([
            "python3", str(self.script), "--version", "v1", "--os", "linux",
            "--arch", "amd64", "--pi-npm-dir", str(self.npm),
            "--output", str(self.output), *extra,
        ], cwd=self.directory, capture_output=True, text=True, timeout=10)

    def test_complete_archive_excludes_private_state_and_relocates(self):
        result = self.launch()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("omitting missing optional extension extensions/missing.ts", result.stderr)
        with tarfile.open(self.output) as archive:
            names = archive.getnames()
            self.assertIn("pi-agent/skills/testing/SKILL.md", names)
            self.assertIn("README.md", names)
            self.assertIn("doc/portable-release.md", names)
            self.assertIn("host/config/global-schema.json", names)
            self.assertIn("sbx-kit/files/home/.pissbox/setup.sh", names)
            self.assertIn("pi-agent/npm/node_modules/.bin/tool", names)
            self.assertEqual([name for name in names if name.startswith(".cache/bin/")],
                             [".cache/bin/go-bridge-linux-amd64", ".cache/bin/pissbox-linux-amd64"])
            for forbidden in ("auth.json", "trust.json", "settings.json", "sessions/private.json",
                              "extensions/private.js", "extensions/tool.test.mjs"):
                self.assertNotIn("pi-agent/" + forbidden, names)
            metadata = json.load(archive.extractfile("release.json"))
            self.assertEqual(metadata, {"schema": 1, "version": "v1", "os": "linux", "arch": "amd64",
                                       "image": "pissbox:release-v1-amd64", "archive": ".cache/images/pissbox-release-amd64.tar"})
            self.assertIn(metadata["archive"], names)
            self.assertIn(metadata["image"], archive.extractfile("sbx-kit/spec.yaml").read().decode())
            settings = json.load(archive.extractfile("pi-agent/settings-co.json"))
            self.assertEqual(settings["extensions"], ["extensions/tool.js"])
            extracted = self.directory / "arbitrary relocated directory"
            archive.extractall(extracted, filter="data")
        run = subprocess.run([str(extracted / "bin/pissbox")], capture_output=True, text=True)
        self.assertEqual(run.stdout, "portable\n")
        self.assertTrue((extracted / ".cache/bin/pissbox-linux-amd64").stat().st_mode & 0o111)
        self.assertEqual(os.readlink(extracted / "pi-agent/npm/node_modules/.bin/tool"),
                         "../@gotgenes/pi-colgrep/package.json")
        self.assertIn("missing.ts", (self.root / "pi-agent/settings-co.json").read_text())

    def test_relocated_package_runs_real_launcher_and_imports_once(self):
        os_name, arch = binary_name().removeprefix("pissbox-").split("-")
        materialize_launcher(self.root)
        bridge = self.put(f".cache/bin/go-bridge-{os_name}-{arch}", "#!/bin/sh\nexit 1\n")
        bridge.chmod(0o755)
        shutil.rmtree(self.npm / "node_modules/native")
        shutil.rmtree(self.npm / "node_modules/native-linux-x64-gnu")
        self.image(arch)
        result = self.launch("--os", os_name, "--arch", arch)
        self.assertEqual(result.returncode, 0, result.stderr)
        extracted = self.directory / "new portable location"
        with tarfile.open(self.output) as archive:
            archive.extractall(extracted, filter="data")

        tools = self.directory / "host tools"
        tools.mkdir()
        sbx = tools / "sbx"
        sbx.write_text(
            '#!/bin/sh\n'
            'printf "%s\\n" "$*" >> "$PORTABLE_TEST_LOG"\n'
            'case "$1 $2" in\n'
            '  "template ls") if [ -f "$PORTABLE_TEST_IMPORTED" ]; then cat "$PORTABLE_TEST_IMPORTED"; fi ;;\n'
            '  "template load") printf "%s\\n" "$PORTABLE_TEST_IMAGE" > "$PORTABLE_TEST_IMPORTED" ;;\n'
            '  "run --env") ;;\n'
            '  *) exit 91 ;;\n'
            'esac\n'
        )
        sbx.chmod(0o755)
        home = self.directory / "home"
        home.mkdir()
        config = self.directory / "host-config.toml"
        config.write_text("")
        log = self.directory / "sbx-calls"
        project = self.directory / "project"
        project.mkdir()
        env = {**os.environ, "HOME": str(home), "XDG_CONFIG_HOME": str(home / "config"),
               "PATH": str(tools) + os.pathsep + os.environ["PATH"],
               "PISSBOX_CONFIG": str(config), "PISSBOX_STATE_DIR": str(home / "state"),
               "PISSBOX_PI_DIR": str(extracted / "pi-agent"),
               "PORTABLE_TEST_LOG": str(log),
               "PORTABLE_TEST_IMPORTED": str(self.directory / "imported-template"),
               "PORTABLE_TEST_IMAGE": f"pissbox:release-v1-{arch}"}
        launcher = extracted / "bin/pissbox"
        help_result = subprocess.run([str(launcher), "--help"], cwd=project, env=env,
                                     capture_output=True, text=True, timeout=10)
        self.assertEqual(help_result.returncode, 0, help_result.stderr)
        self.assertFalse(log.exists())
        for _ in range(2):
            run = subprocess.run([str(launcher), "-y", "--name", "portable-test", str(project)],
                                 cwd=project, env=env, capture_output=True, text=True, timeout=10)
            self.assertEqual(run.returncode, 0, run.stderr)
        calls = log.read_text().splitlines()
        self.assertEqual(calls.count("template ls --quiet"), 2)
        self.assertEqual([call for call in calls if call.startswith("template load ")],
                         [f"template load {extracted / '.cache/images' / f'pissbox-release-{arch}.tar'}"])
        starts = [call for call in calls if call.startswith("run ")]
        self.assertEqual(len(starts), 2)
        self.assertTrue(all(str(extracted / "pi-agent") in call for call in starts))
        self.assertTrue(all(str(self.root) not in call for call in calls))

    def test_make_release_automatically_packages_arm_dependencies_for_macos(self):
        shutil.copy2(ROOT / "Makefile", self.root / "Makefile")
        shutil.copy2(ROOT / "bin/build-release-npm", self.root / "bin/build-release-npm")
        for name in ("build-launcher", "build-bridge", "build-image"):
            script = self.put("bin/" + name, "#!/bin/sh\nexit 0\n")
            script.chmod(0o755)
        shutil.rmtree(self.npm / "node_modules/native-linux-x64-gnu")
        self.package("native", {"name": "native", "optionalDependencies": {"native-linux-arm64-gnu": "1"}})
        self.package("native-linux-arm64-gnu", {"name": "native-linux-arm64-gnu", "os": ["linux"], "cpu": ["arm64"]})
        manifests = self.root / "tools/release/npm"
        manifests.mkdir(parents=True)
        for name in ("package.json", "package-lock.json"):
            shutil.copy2(self.npm / name, manifests / name)
        self.image("arm64")
        private = self.put("pi-agent/npm/node_modules/private-file", "do not use this amd64 tree")
        tools = self.directory / "docker tools"
        tools.mkdir()
        docker = tools / "docker"
        docker.write_text('''#!/usr/bin/env python3
import os, sys, tarfile
from pathlib import Path
assert sys.argv[sys.argv.index("--platform") + 1] == "linux/arm64"
assert "pissbox:release-v1-arm64" in sys.argv
with tarfile.open(fileobj=sys.stdin.buffer, mode="r|*") as source:
    assert source.getnames() == ["package.json", "package-lock.json"]
prepared = Path(os.environ["RELEASE_TEST_PREPARED_NPM"])
with tarfile.open(fileobj=sys.stdout.buffer, mode="w|") as output:
    for name in ("package.json", "package-lock.json", "node_modules"):
        output.add(prepared / name, arcname=name)
''')
        docker.chmod(0o755)
        result = subprocess.run(["make", "release", "VERSION=v1", "OS=darwin", "ARCH=arm64",
                                 f"ARCHIVE={self.output}"], cwd=self.root, capture_output=True,
                                text=True, timeout=15,
                                env={**os.environ, "PATH": str(tools) + os.pathsep + os.environ["PATH"],
                                     "RELEASE_TEST_PREPARED_NPM": str(self.npm)})
        self.assertEqual(result.returncode, 0, result.stderr)
        with tarfile.open(self.output) as archive:
            metadata = json.load(archive.extractfile("release.json"))
            self.assertEqual((metadata["os"], metadata["arch"]), ("darwin", "arm64"))
            self.assertIn(".cache/bin/pissbox-darwin-arm64", archive.getnames())
            native = json.load(archive.extractfile("pi-agent/npm/node_modules/native-linux-arm64-gnu/package.json"))
            self.assertEqual(native["cpu"], ["arm64"])
            self.assertNotIn("pi-agent/npm/node_modules/private-file", archive.getnames())
        self.assertEqual(private.read_text(), "do not use this amd64 tree")

    def test_selects_macos_binary_but_linux_dependencies(self):
        result = self.launch("--os", "darwin")
        self.assertEqual(result.returncode, 0, result.stderr)
        with tarfile.open(self.output) as archive:
            self.assertIn(".cache/bin/pissbox-darwin-amd64", archive.getnames())
            self.assertNotIn(".cache/bin/pissbox-linux-amd64", archive.getnames())

    def test_wrong_cpu_tree_is_rejected_before_output(self):
        self.image("arm64")
        result = self.launch("--arch", "arm64")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("incompatible with linux/arm64", result.stderr)
        self.assertFalse(self.output.exists())

    def test_required_transitive_dependencies_must_be_complete(self):
        self.package("remote-pi", {"name": "remote-pi", "dependencies": {"ws": "1", "zod": "1"}})
        result = self.launch()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Missing required npm package: ws", result.stderr)
        self.assertFalse(self.output.exists())
        self.package("ws", {"name": "ws"})
        result = self.launch()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Missing required npm package: zod", result.stderr)
        self.package("remote-pi/node_modules/zod", {"name": "zod"})
        self.assertEqual(self.launch().returncode, 0)

    def test_optional_override_and_example_manifests_do_not_require_dependencies(self):
        self.package("remote-pi", {"name": "remote-pi", "dependencies": {"optional": "1"},
                                   "optionalDependencies": {"optional": "1"}})
        example = self.npm / "node_modules/remote-pi/examples/package.json"
        example.parent.mkdir()
        example.write_text('{"name":"example","dependencies":{"not-installed":"1"},"cpu":["arm64"]}')
        self.package("@scope/parent", {"name": "@scope/parent", "dependencies": {"nested": "1"}})
        self.package("@scope/parent/node_modules/nested", {"name": "nested"})
        result = self.launch()
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_missing_selected_native_optional_dependency_is_rejected(self):
        shutil.rmtree(self.npm / "node_modules/native-linux-x64-gnu")
        result = self.launch()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Missing required npm package: native-linux-x64-gnu", result.stderr)
        self.assertFalse(self.output.exists())

    def test_rejects_missing_binary_image_and_dependency_inputs(self):
        cases = (".cache/bin/pissbox-linux-amd64", ".cache/images/pissbox-release-v1-amd64.tar")
        for name in cases:
            with self.subTest(name=name):
                path = self.root / name
                data = path.read_bytes()
                mode = path.stat().st_mode
                path.unlink()
                result = self.launch()
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse(self.output.exists())
                path.write_bytes(data)
                path.chmod(mode)
        (self.npm / "package-lock.json").unlink()
        self.assertNotEqual(self.launch().returncode, 0)
        self.assertFalse(self.output.exists())

    def test_rejects_wrong_image_tag_and_architecture(self):
        for kwargs in ({"tag": "pissbox:local"}, {"config_arch": "arm64"}):
            with self.subTest(kwargs=kwargs):
                self.image(**kwargs)
                self.assertNotEqual(self.launch().returncode, 0)
                self.assertFalse(self.output.exists())

    def test_image_archive_cannot_bundle_unrelated_images_or_tags(self):
        for manifest in (
            [{"Config": "config.json", "RepoTags": ["pissbox:release-v1-amd64", "private:latest"]}],
            [{"Config": "config.json", "RepoTags": ["pissbox:release-v1-amd64"]},
             {"Config": "private.json", "RepoTags": ["private:latest"]}],
        ):
            with self.subTest(manifest=manifest):
                path = self.image()
                with tarfile.open(path, "a") as archive:
                    content = json.dumps(manifest).encode()
                    info = tarfile.TarInfo("manifest.json")
                    info.size = len(content)
                    archive.addfile(info, io.BytesIO(content))
                result = self.launch()
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("must contain only", result.stderr)
                self.assertFalse(self.output.exists())

    def test_image_archive_requires_declared_layer_files(self):
        image = self.root / ".cache/images/pissbox-release-v1-amd64.tar"
        for layers in (None, ["missing-layer.tar"]):
            with self.subTest(layers=layers):
                with tarfile.open(image, "w") as archive:
                    for name, data in {
                        "manifest.json": [{"Config": "config.json", "RepoTags": ["pissbox:release-v1-amd64"],
                                           "Layers": layers}],
                        "config.json": {"os": "linux", "architecture": "amd64"},
                    }.items():
                        content = json.dumps(data).encode()
                        member = tarfile.TarInfo(name)
                        member.size = len(content)
                        archive.addfile(member, io.BytesIO(content))
                result = self.launch()
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse(self.output.exists())

    def test_external_extension_references_and_links_are_rejected(self):
        profile = self.root / "pi-agent/settings-co.json"
        original = profile.read_text()
        for entry in ("/private/tool.js", "../private/tool.js"):
            profile.write_text(json.dumps({"extensions": [entry]}))
            result = self.launch()
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("External extension reference", result.stderr)
        profile.write_text(original)
        (self.npm / "node_modules/.bin/escape").symlink_to("/etc/passwd")
        result = self.launch()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Symlink escapes", result.stderr)
        self.assertFalse(self.output.exists())

    def test_existing_output_is_never_overwritten(self):
        self.output.write_bytes(b"keep me")
        self.assertNotEqual(self.launch().returncode, 0)
        self.assertEqual(self.output.read_bytes(), b"keep me")

    def test_invalid_release_id_fails_before_output(self):
        result = self.launch("--version", "../private")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Invalid release ID", result.stderr)
        self.assertFalse(self.output.exists())

    def test_make_release_builds_then_packages_without_import(self):
        shutil.copy2(ROOT / "Makefile", self.root / "Makefile")
        log = self.directory / "build calls"
        for name in ("build-launcher", "build-bridge", "build-image", "release"):
            path = self.root / "bin" / name
            path.write_text('#!/bin/sh\nprintf "%s\\n" "' + name + ' $*" >> "$RELEASE_TEST_LOG"\n')
            path.chmod(0o755)
        builder = self.root / "bin/build-release-npm"
        builder.write_text('#!/bin/sh\nprintf "%s\\n" "build-release-npm $*" >> "$RELEASE_TEST_LOG"\n'
                           'if [ "$RELEASE_TEST_NPM_FAIL" = 1 ]; then exit 7; fi\n'
                           'printf "%s\\n" "$RELEASE_TEST_NPM_DIR"\n')
        builder.chmod(0o755)
        for mode in ("override", "automatic", "install failure"):
            with self.subTest(mode=mode):
                log.unlink(missing_ok=True)
                args = ["make", "release", "VERSION=v1", "OS=darwin", "ARCH=arm64",
                        f"ARCHIVE={self.output}", "PYTHON=sh"]
                if mode == "override":
                    args.append(f"PI_NPM_DIR={self.npm}")
                result = subprocess.run(args, cwd=self.root, capture_output=True, text=True,
                                        env={**os.environ, "RELEASE_TEST_LOG": str(log),
                                             "RELEASE_TEST_NPM_DIR": str(self.npm),
                                             "RELEASE_TEST_NPM_FAIL": "1" if mode == "install failure" else "0"},
                                        timeout=10)
                calls = log.read_text().splitlines()
                self.assertEqual(calls[:3], ["build-launcher --all", "build-bridge --all",
                                            "build-image --release v1 --arm64"])
                if mode != "override":
                    self.assertEqual(calls[3], "build-release-npm --release v1 --arch arm64")
                if mode == "install failure":
                    self.assertNotEqual(result.returncode, 0)
                    self.assertEqual(len(calls), 4)
                else:
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual(calls[-1], f"release --version v1 --os darwin --arch arm64 --pi-npm-dir {self.npm} --output {self.output}")


if __name__ == "__main__":
    unittest.main()
