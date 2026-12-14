import os
import subprocess
import tempfile
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "sbx-kit/files/home/.pissbox/scripts/link-pi-agent.sh"


class LocalSkillsTests(unittest.TestCase):
    def setUp(self):
        fixtures = ROOT / ".cache/test-fixtures"
        fixtures.mkdir(parents=True, exist_ok=True)
        self.temp = tempfile.TemporaryDirectory(dir=fixtures)
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name).resolve()
        self.home = self.root / "home"
        self.pi = self.root / "pi"
        self.skills = self.root / "local skills"
        for path in (self.home, self.pi, self.skills):
            path.mkdir()
        self.target = self.home / ".agents/skills/pissbox-local"

    def run_setup(self, skills=None):
        env = dict(os.environ, HOME=str(self.home), PISSBOX_PI_DIR=str(self.pi))
        env.pop("PISSBOX_SKILLS_DIR", None)
        if skills is not None:
            env["PISSBOX_SKILLS_DIR"] = str(skills)
        return subprocess.run(["sh", str(SCRIPT)], env=env, capture_output=True, text=True)

    def test_links_machine_skills_without_changing_shared_pi(self):
        for _ in range(2):
            result = self.run_setup(self.skills)
            self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.target.readlink(), self.skills)
        self.assertEqual(list(self.pi.iterdir()), [])

    def test_omitted_skills_keep_existing_setup_behavior(self):
        result = self.run_setup()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(self.target.exists())

    def test_refuses_existing_data_or_different_link(self):
        self.target.parent.mkdir(parents=True)
        for kind in ("file", "directory", "symlink"):
            with self.subTest(kind=kind):
                if kind == "file":
                    self.target.write_text("keep")
                elif kind == "directory":
                    self.target.mkdir()
                else:
                    self.target.symlink_to(self.root / "missing")
                result = self.run_setup(self.skills)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("Refusing to replace", result.stderr)
                if kind == "directory":
                    self.target.rmdir()
                else:
                    self.target.unlink()

    def test_rejects_relative_or_missing_mount(self):
        for path in ("relative", self.root / "missing"):
            with self.subTest(path=path):
                result = self.run_setup(path)
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse(self.target.exists())


if __name__ == "__main__":
    unittest.main()
