import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch


ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "sbx-kit/files/home/.pissbox/scripts/project-setup.sh"
SPEC = ROOT / "sbx-kit/spec.yaml"
TOOL_PATH = os.environ["PATH"] + os.pathsep + str(ROOT / ".cache/bin")


class ProjectSetupTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        if not shutil.which("tomljson", path=TOOL_PATH) or not shutil.which("jq", path=TOOL_PATH):
            raise unittest.SkipTest("Project setup integration tests require tomljson and jq; see sbx-kit/README.md")

    def setUp(self):
        fixtures = ROOT / ".cache/test-fixtures"
        fixtures.mkdir(parents=True, exist_ok=True)
        directory = tempfile.TemporaryDirectory(dir=fixtures)
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.home = self.root / "home"
        scripts = self.home / ".pissbox/scripts"
        scripts.mkdir(parents=True)
        (scripts / SCRIPT.name).symlink_to(SCRIPT)
        self.workspace = self.root / "project with spaces"
        self.workspace.mkdir()
        self.config = self.workspace / ".pissbox.toml"

    def run_setup(self, workspace=None, args=(), **env):
        # Exercise the kit command with the real TOML parser and an isolated home.
        command = next(line.split("command: '", 1)[1][:-1]
                       for line in SPEC.read_text().splitlines()
                       if SCRIPT.name in line)
        environment = {key: value for key, value in os.environ.items()
                       if not key.startswith("PISSBOX_")
                       and key not in ("SANDBOX_NAME", "BASH_ENV", "ENV")}
        return subprocess.run(
            ["sh", "-c", command + ' "$@"', "project-setup", *args], cwd=self.root,
            env={**environment, "HOME": str(self.home), "PATH": TOOL_PATH,
                 "PISSBOX_WORKSPACE_DIR": str(self.workspace) if workspace is None else workspace,
                 **env},
            text=True, capture_output=True, timeout=5,
        )

    def test_ordinary_setup_ignores_ambient_isolation_and_shell_hooks(self):
        outer_state = self.root / "outer-isolation"
        outer_state.mkdir()
        hook = self.root / "ambient-shell-hook"
        hook.write_text('touch "$HOME/ambient-hook-ran"\nexit 91\n')
        self.config.write_text('setup = ["touch project-setup-ran"]\n')
        with patch.dict(os.environ, {
            "PISSBOX_ISOLATION_DIR": str(outer_state), "SANDBOX_NAME": "outer-sandbox",
            "BASH_ENV": str(hook), "ENV": str(hook),
        }):
            result = self.run_setup()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue((self.workspace / "project-setup-ran").is_file())
        self.assertEqual(list(outer_state.iterdir()), [])
        self.assertFalse((self.home / "ambient-hook-ran").exists())
        self.assertFalse((self.home / ".pissbox/isolation-started").exists())

    def test_validation_only_returns_data_without_workspace_env_or_running_commands(self):
        self.config.write_text('workspaces = [".."]\nsetup = ["touch host-marker"]\n')
        result = subprocess.run(
            ["bash", str(SCRIPT), "--validate", str(self.config)],
            cwd=self.workspace, env={"PATH": TOOL_PATH},
            text=True, capture_output=True, timeout=5,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(result.stdout),
                         {"workspaces": [".."], "setup": ["touch host-marker"], "isolated_directories": []})
        self.assertFalse((self.workspace / "host-marker").exists())
        self.config.write_text("")
        result = subprocess.run(
            ["bash", str(SCRIPT), "--validate", str(self.config)],
            env={"PATH": TOOL_PATH}, text=True, capture_output=True, timeout=5,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(result.stdout), {"setup": [], "workspaces": [], "isolated_directories": []})

    def test_invalid_validation_arguments_fail_without_workspace_access(self):
        for args in (("--validate",), ("--validate", ""), ("--validate", "--unknown"), ("extra",)):
            with self.subTest(args=args):
                result = subprocess.run(
                    ["bash", str(SCRIPT), *args], env={"PATH": TOOL_PATH},
                    text=True, capture_output=True, timeout=5,
                )
                self.assertNotEqual(result.returncode, 0)
                self.assertNotIn("PISSBOX_WORKSPACE_DIR", result.stderr)

    def test_missing_config_is_a_noop_and_legacy_script_is_not_executed(self):
        (self.workspace / ".pissbox").write_text("exit 42\n")
        result = self.run_setup()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stderr, "")
        self.assertEqual(list(self.workspace.iterdir()), [self.workspace / ".pissbox"])

    def test_empty_config_or_setup_is_a_noop(self):
        for config in ("", "# no project setup\n", "setup = []\n", 'setup = [""]\n',
                       'workspaces = [".."]\n'):
            with self.subTest(config=config):
                self.config.write_text(config)
                result = self.run_setup()
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(result.stderr, "")

    def test_runs_commands_in_order_in_one_shell_in_primary_workspace(self):
        self.config.write_text(r"""
# Literal TOML strings preserve shell quotes, dollar signs and backslashes.
setup = [
  'steps=(one two)',
  'printf "%s\n" "${steps[@]}" > steps',
  'printf "%s\n" "$PWD" > working-directory',
  'export SETUP_MESSAGE="hello from setup"',
  'mkdir nested',
  'cd nested',
  '''
printf "%s\n" "$SETUP_MESSAGE" > message
printf "%s\n" "$HOME" >> message
''',
]
""")
        result = self.run_setup()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.workspace / "steps").read_text(), "one\ntwo\n")
        self.assertEqual((self.workspace / "working-directory").read_text(), f"{self.workspace}\n")
        self.assertEqual((self.workspace / "nested/message").read_text(), f"hello from setup\n{self.home}\n")
        self.assertFalse(self.config.stat().st_mode & 0o111)

    def test_errors_stop_remaining_commands_and_propagate_status(self):
        for failure, status in (("exit 23", 23), ("false", 1),
                                ("false | true", 1), ('echo "${UNSET_PROJECT_SETUP_VALUE:?}"', 1)):
            with self.subTest(failure=failure):
                self.config.write_text("setup = " + json.dumps([failure, "touch marker"]))
                result = self.run_setup()
                self.assertEqual(result.returncode, status, result.stderr)
                self.assertFalse((self.workspace / "marker").exists())

    def test_invalid_toml_or_schema_runs_no_commands(self):
        for config in (
            'setup = ["touch marker",',
            'setup = ["touch marker"]\nsetup = []',
            'setup = "touch marker"',
            'setup = ["touch marker", 7]',
            'setup = ["touch marker", ["nested"]]',
            'setup = ["touch marker", "\\u0000"]',
            'setup = ["touch marker"]\nsetpu = []',
            '[setup]\ncommands = ["touch marker"]',
        ):
            with self.subTest(config=config):
                self.config.write_text(config)
                result = self.run_setup()
                self.assertNotEqual(result.returncode, 0, result.stderr)
                self.assertFalse((self.workspace / "marker").exists())

    def test_workspace_setting_is_validated_but_does_not_change_setup_directory(self):
        self.config.write_text('workspaces = [".."]\nsetup = [\'printf "%s" "$PWD" > marker\']\n')
        result = self.run_setup()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.workspace / "marker").read_text(), str(self.workspace))

    def test_invalid_config_path_is_not_silently_skipped(self):
        self.config.mkdir()
        result = self.run_setup()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("readable TOML file", result.stderr)
        self.config.rmdir()
        self.config.symlink_to(self.workspace / "missing")
        result = self.run_setup()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("readable TOML file", result.stderr)

    def test_missing_or_relative_workspace_is_rejected(self):
        for workspace in ("", "project with spaces", str(self.root / "missing")):
            with self.subTest(workspace=workspace):
                result = self.run_setup(workspace)
                self.assertNotEqual(result.returncode, 0)

    def test_isolated_directory_schema_rejects_unsafe_or_overlapping_paths(self):
        invalid = [None, "node_modules", [7], [""], ["/node_modules"], ["."], [".."],
                   ["a/../node_modules"], ["a/./node_modules"], ["a//node_modules"],
                   ["node_modules/"], ["a:b"], ["a\nb"], ["a\tb"], ["a\x00b"],
                   ["a\x7fb"], ["a\x85b"], ["a", "a"], ["a", "a/b"], ["a/b", "a"]]
        for paths in invalid:
            with self.subTest(paths=paths):
                # JSON arrays/strings are valid TOML values except null, represented as a table.
                value = "{}" if paths is None else json.dumps(paths)
                self.config.write_text('setup = ["touch marker"]\nisolated_directories = ' + value)
                result = self.run_setup()
                self.assertNotEqual(result.returncode, 0, result.stderr)
                self.assertFalse((self.workspace / "marker").exists())
        self.config.write_text('isolated_directories = ["node_modules", "packages/app/node_modules"]')
        result = self.run_setup(args=("--validate", str(self.config)))
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_direct_launch_refuses_isolation_before_project_setup(self):
        self.config.write_text('isolated_directories = ["node_modules"]\nsetup = ["touch marker"]')
        result = self.run_setup(PISSBOX_ISOLATION_DIR="")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("pissbox isolation adapter", result.stderr)
        self.assertFalse((self.workspace / "marker").exists())
        result = self.run_setup(args=("--validate", str(self.config)), PISSBOX_ISOLATION_DIR="")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(result.stdout)["isolated_directories"], ["node_modules"])
        self.assertFalse((self.workspace / "marker").exists())

    def test_deferred_creation_records_identity_without_running_project_setup(self):
        state = self.root / "isolation"
        state.mkdir()
        self.config.write_text('setup = ["touch marker"]')
        env = {"PISSBOX_ISOLATION_DIR": str(state), "SANDBOX_NAME": "assigned-name"}
        result = self.run_setup(**env)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((state / "name").read_text(), "assigned-name\n")
        self.assertFalse((state / "name.next").exists())
        self.assertFalse((self.workspace / "marker").exists())
        self.assertFalse((self.home / ".pissbox/isolation-ready").exists())
        result = self.run_setup(args=("--finalize-isolation",), **env)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue((self.workspace / "marker").exists())
        self.assertEqual((self.home / ".pissbox/isolation-ready").read_text(), str(state) + "\n")
        (self.workspace / "marker").unlink()
        result = self.run_setup(args=("--finalize-isolation",), **env)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.workspace / "marker").exists())

    def test_failed_project_commands_leave_isolation_ready_without_replay(self):
        state = self.root / "isolation"
        state.mkdir()
        env = {"PISSBOX_ISOLATION_DIR": str(state), "SANDBOX_NAME": "assigned-name"}
        self.config.write_text('setup = ["touch started", "exit 23"]')
        result = self.run_setup(args=("--finalize-isolation",), **env)
        self.assertEqual(result.returncode, 23, result.stderr)
        self.assertEqual((self.home / ".pissbox/isolation-ready").read_text(), str(state) + "\n")
        self.config.write_text('setup = ["touch replayed"]')
        result = self.run_setup(args=("--finalize-isolation",), **env)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.workspace / "replayed").exists())

    def test_interrupted_project_commands_leave_isolation_ready(self):
        state = self.root / "isolation"
        state.mkdir()
        self.config.write_text("setup = " + json.dumps([
            'test "$(cat "$HOME/.pissbox/isolation-ready")" = "$PISSBOX_ISOLATION_DIR"',
            'kill -INT "$$"',
            'touch should-not-run',
        ]))
        result = self.run_setup(args=("--finalize-isolation",), PISSBOX_ISOLATION_DIR=str(state))
        self.assertEqual(result.returncode, 130, result.stderr)
        self.assertEqual((self.home / ".pissbox/isolation-ready").read_text(), str(state) + "\n")
        self.assertFalse((self.workspace / "should-not-run").exists())

    def test_isolation_requires_runtime_identity_and_finalize_requires_persisted_env(self):
        state = self.root / "isolation"
        state.mkdir()
        for name in ("", "-unsafe", "bad/name", "bad\nname"):
            with self.subTest(name=name):
                result = self.run_setup(PISSBOX_ISOLATION_DIR=str(state), SANDBOX_NAME=name)
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse((state / "name").exists())
        result = self.run_setup(args=("--finalize-isolation",), PISSBOX_ISOLATION_DIR="")
        self.assertNotEqual(result.returncode, 0)

    def test_empty_or_removed_config_finalizes_ready(self):
        state = self.root / "isolation"
        state.mkdir()
        result = self.run_setup(args=("--finalize-isolation",), PISSBOX_ISOLATION_DIR=str(state))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.home / ".pissbox/isolation-ready").read_text(), str(state) + "\n")

    def test_hook_is_last_creation_step_and_not_the_pi_entrypoint(self):
        spec = SPEC.read_text()
        self.assertIn("entrypoint:\n    - pi\n    - --offline\n", spec)
        install = spec.split("  install:\n", 1)[1]
        commands = [line for line in install.splitlines() if "- command:" in line]
        self.assertIn(SCRIPT.name, commands[-1])
        self.assertIn('user: "1000"', install.split(SCRIPT.name, 1)[1])


if __name__ == "__main__":
    unittest.main()
