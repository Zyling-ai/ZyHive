#!/usr/bin/env python3
"""Unit tests for scripts/scan-secrets.py.

Synthetic secret fixtures are assembled dynamically at runtime so this test
file itself contains zero secret literals.
"""

from __future__ import annotations

import importlib.util
import io
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path


SCRIPT_PATH = Path(__file__).resolve().parents[1] / "scan-secrets.py"
SPEC = importlib.util.spec_from_file_location("scan_secrets", SCRIPT_PATH)
assert SPEC is not None and SPEC.loader is not None
scan_secrets = importlib.util.module_from_spec(SPEC)
import sys

sys.modules["scan_secrets"] = scan_secrets
SPEC.loader.exec_module(scan_secrets)


class ScanSecretsTest(unittest.TestCase):
    def test_detects_github_pat_and_prefix(self) -> None:
        full_pat = "github_" + "pat_" + "11ABCDEFG0" + "1234567890abcdef"
        prefix_pat = "github_" + "pat_" + "11ABCDEFG0..."
        for sample in (full_pat, prefix_pat):
            findings = scan_secrets.scan_text("CHANGELOG.md", f"revoke old token {sample}\n")
            rules = {f.rule for f in findings}
            self.assertIn("github-token", rules)

    def test_detects_sshpass_and_shell_default_password(self) -> None:
        pw = "Sup3r" + "S3cr3t!"
        sshpass_line = "ssh" + "pass -p " + f"'{pw}' ssh deploy@192.0.2.10\n"
        findings = scan_secrets.scan_text("scripts/deploy.sh", sshpass_line)
        self.assertIn("sshpass-literal", {f.rule for f in findings})

        default_line = 'PASSWORD="${HIVE_ROOT_' + 'PASS:-' + pw + '}"\n'
        findings2 = scan_secrets.scan_text("CHANGELOG.md", default_line)
        self.assertIn("shell-default-secret", {f.rule for f in findings2})

    def test_allows_redacted_shell_default(self) -> None:
        line = 'PASSWORD="${HIVE_ROOT_PASS:-<REDACTED>}"\n'
        findings = scan_secrets.scan_text("CHANGELOG.md", line)
        self.assertEqual(findings, [])

    def test_detects_private_key_block(self) -> None:
        header = "-----BEGIN OPENSSH " + "PRIVATE KEY-----\n"
        findings = scan_secrets.scan_text("docs/key.md", header)
        self.assertIn("private-key-block", {f.rule for f in findings})

    def test_detects_cloud_and_llm_keys(self) -> None:
        samples = [
            ("anthropic-key", "sk-" + "ant-" + "api03-AbCdEfGhIjKlMnOpQrStUvWx"),
            ("openai-key", "sk-" + "proj-" + "AbCdEfGhIjKlMnOpQrStUvWxYz12"),
            ("aws-access-key", "AKIA" + "IOSFODNN7EXAMPLE"),
            ("google-api-key", "AIza" + "SyD1234567890abcdef1234567890abcdef"),
        ]
        for expected_rule, value in samples:
            # Make AWS sample not contain "EXAMPLE" placeholder substring
            if expected_rule == "aws-access-key":
                value = "AKIA" + "9876543210ABCDEF"
            findings = scan_secrets.scan_text("config.json", f'key="{value}"\n')
            self.assertIn(expected_rule, {f.rule for f in findings}, f"missed {expected_rule}")

    def test_allows_example_placeholders(self) -> None:
        text = (
            '{"apiKeys": {"anthropic": "sk-ant-YOUR-KEY-HERE"}, '
            '"token": "change-me-in-production"}\n'
        )
        findings = scan_secrets.scan_text("aipanel.example.json", text)
        self.assertEqual(findings, [])

    def test_detects_insecure_ssh_and_internal_infra(self) -> None:
        script = (
            "ssh -o StrictHostKey" + "Checking=no -o UserKnownHosts" + "File=/dev/null "
            + "ro" + "ot@1.2.3.4\n"
            + "client.set_missing_host_key_policy(paramiko.AutoAdd" + "Policy())\n"
            + "INSTANCE=" + "i-0123456789" + "abcdef0\n"
        )
        findings = scan_secrets.scan_text("scripts/ops.sh", script)
        rules = {f.rule for f in findings}
        self.assertIn("insecure-ssh-automation", rules)
        self.assertIn("root-public-ip", rules)
        self.assertIn("ec2-instance-id", rules)

    def test_allows_rfc5737_doc_ip(self) -> None:
        findings = scan_secrets.scan_text("docs/example.md", "ssh root@203.0.113.10\n")
        self.assertEqual(findings, [])

    def test_rejects_tracked_credential_filenames(self) -> None:
        self.assertTrue(scan_secrets.check_filename("credentials.env"))
        self.assertTrue(scan_secrets.check_filename(".env"))
        self.assertTrue(scan_secrets.check_filename("keys/server.pem"))
        self.assertTrue(scan_secrets.check_filename("id_ed25519"))
        self.assertEqual(scan_secrets.check_filename(".env.example"), [])

    def test_cli_never_echoes_secret_value(self) -> None:
        secret = "ghp_" + "Zx9Yw8Vu7Ts6Rq5Po4Nm3Lk2Ji1H"
        with tempfile.TemporaryDirectory() as tmp:
            leak = Path(tmp) / "leak.txt"
            leak.write_text(f"token={secret}\n", encoding="utf-8")
            stdout, stderr = io.StringIO(), io.StringIO()
            with redirect_stdout(stdout), redirect_stderr(stderr):
                rc = scan_secrets.main([str(leak)])
            self.assertEqual(rc, 1)
            combined = stdout.getvalue() + stderr.getvalue()
            self.assertNotIn(secret, combined)
            self.assertIn("github-token", combined)


if __name__ == "__main__":
    unittest.main()
