#!/usr/bin/env python3
"""Repository-wide secret, credential, and unsafe infrastructure scanner.

Uses only the Python standard library so it runs identically in local
developer shells, pre-release checks, and GitHub Actions CI without external
dependencies.

Security note: this script NEVER prints matched secret values to stdout or
stderr. It reports only file paths, line numbers, and rule identifiers.
"""

from __future__ import annotations

import ipaddress
import re
import subprocess
import sys
from dataclasses import dataclass
from pathlib import Path
from typing import Iterable


ROOT = Path(__file__).resolve().parents[1]

# Inline escape hatch for carefully reviewed synthetic fixtures.
ALLOW_MARKER = "scan-secrets: allow"

# Placeholders that represent documentation/example markers rather than secrets.
PLACEHOLDER_SUBSTRINGS = (
    "<redacted>",
    "redacted",
    "your-key",
    "your_key",
    "your-token",
    "your_token",
    "your-pass",
    "your_pass",
    "your-secret",
    "your_secret",
    "change-me",
    "changeme",
    "replace-me",
    "placeholder",
    "example",
    "dummy",
    "fake",
    "mock",
    "test-token",
    "test_token",
    "test-key",
    "test_key",
    "test-secret",
    "test_secret",
    "xxxxx",
    "00000",
    "留空",
    "占位",
)

# Files skipped from full line scanning (lockfiles with integrity hashes, etc.).
SKIP_EXACT = {
    "ui/package-lock.json",
}

# Minified bundle directories scanned only with high-confidence token rules so
# bundled vendor libraries do not produce noisy false positives while still
# catching accidentally embedded real keys/PATs.
HIGH_CONFIDENCE_ONLY_PREFIXES = (
    "cmd/aipanel/ui_dist/",
    "ui/dist/",
)

# Tracked filenames that must never enter a public repository.
FORBIDDEN_FILE_PATTERNS: tuple[tuple[str, re.Pattern[str]], ...] = (
    (
        "tracked-env-file",
        re.compile(r"(?:^|/)(?:\.env(?:\.[^/]+)?|[^/]+\.env)$", re.IGNORECASE),
    ),
    (
        "tracked-private-key-file",
        re.compile(r"(?:^|/)(?:id_rsa(?:\.[^/]+)?|id_ed25519(?:\.[^/]+)?|[^/]+\.(?:pem|key|p12|pfx))$", re.IGNORECASE),
    ),
    (
        "tracked-secrets-file",
        re.compile(r"(?:^|/)\.secrets(?:\.[^/]+)?$", re.IGNORECASE),
    ),
)

ALLOWED_ENV_EXAMPLES = {
    ".env.example",
    ".env.sample",
    ".env.template",
}


@dataclass(frozen=True)
class Finding:
    path: str
    line: int
    rule: str
    message: str


@dataclass(frozen=True)
class RegexRule:
    rule_id: str
    pattern: re.Pattern[str]
    message: str
    high_confidence: bool = True
    check_placeholder: bool = True
    ignore_test_files: bool = False


RULES: tuple[RegexRule, ...] = (
    RegexRule(
        rule_id="github-token",
        pattern=re.compile(r"\b(?:github_pat|ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{8,}(?:_[A-Za-z0-9]{8,})?"),
        message="GitHub Personal Access Token (or unredacted token prefix) detected",
        high_confidence=True,
    ),
    RegexRule(
        rule_id="gitlab-token",
        pattern=re.compile(r"\bglpat-[A-Za-z0-9_-]{12,}\b"),
        message="GitLab Personal Access Token detected",
        high_confidence=True,
    ),
    RegexRule(
        rule_id="private-key-block",
        pattern=re.compile(r"-----BEGIN (?:RSA |DSA |EC |OPENSSH |PGP |ENCRYPTED )?PRIVATE KEY-----"),
        message="PEM/OpenSSH private key block detected",
        high_confidence=True,
        check_placeholder=False,
    ),
    RegexRule(
        rule_id="anthropic-key",
        pattern=re.compile(r"\bsk-ant-[A-Za-z0-9_-]{16,}\b"),
        message="Anthropic API key detected",
        high_confidence=True,
    ),
    RegexRule(
        rule_id="openai-key",
        pattern=re.compile(r"\b(?:sk-proj-[A-Za-z0-9_-]{20,}|sk-or-v1-[A-Za-z0-9_-]{20,}|sk-[A-Za-z0-9]{28,})\b"),
        message="OpenAI/OpenRouter API key detected",
        high_confidence=True,
    ),
    RegexRule(
        rule_id="google-api-key",
        pattern=re.compile(r"\bAIza[0-9A-Za-z_-]{35}\b"),
        message="Google API key detected",
        high_confidence=True,
    ),
    RegexRule(
        rule_id="aws-access-key",
        pattern=re.compile(r"\b(?:AKIA|ASIA)[0-9A-Z]{16}\b"),
        message="AWS access key ID detected",
        high_confidence=True,
    ),
    RegexRule(
        rule_id="slack-token",
        pattern=re.compile(r"\bxox[baprs]-[0-9A-Za-z-]{16,}\b"),
        message="Slack token detected",
        high_confidence=True,
    ),
    RegexRule(
        rule_id="telegram-bot-token",
        pattern=re.compile(r"\b\d{8,10}:AA[0-9A-Za-z_-]{30,}\b"),
        message="Telegram Bot API token detected",
        high_confidence=True,
    ),
    RegexRule(
        rule_id="sshpass-literal",
        pattern=re.compile(r"\bsshpass\s+-p\s+['\"]?(?!\$|<)[^\s'\"]{4,}"),
        message="Hardcoded password passed to sshpass -p",
        high_confidence=False,
    ),
    RegexRule(
        rule_id="shell-default-secret",
        pattern=re.compile(
            r"\$\{[A-Za-z0-9_]*(?:PASS(?:WORD|WD)?|SECRET|TOKEN|API_?KEY|PRIVATE_?KEY|CREDENTIAL)[A-Za-z0-9_]*:-(?!\}|\$|<[^>]+>)[^}\s]{4,}\}"
        ),
        message="Hardcoded literal fallback default in shell secret variable expansion",
        high_confidence=False,
    ),
    RegexRule(
        rule_id="hardcoded-privileged-password",
        pattern=re.compile(
            r"""(?i)\b(?:ROOT_?PASS(?:WORD)?|HIVE_ROOT_PASS|SSH_PASS(?:WORD)?|DB_PASS(?:WORD)?|ADMIN_PASS(?:WORD)?)\s*[:=]\s*["']?(?!\$|<|\{\{|os\.Getenv|process\.env)[^\s"'`,;)}]{4,}"""
        ),
        message="Hardcoded privileged password assignment detected",
        high_confidence=False,
        ignore_test_files=True,
    ),
    RegexRule(
        rule_id="insecure-ssh-automation",
        pattern=re.compile(r"\bAutoAddPolicy\b|StrictHostKeyChecking\s*=\s*no\b|UserKnownHostsFile\s*=\s*/dev/null\b"),
        message="Insecure SSH host-key verification bypass detected",
        high_confidence=False,
    ),
    RegexRule(
        rule_id="ec2-instance-id",
        pattern=re.compile(r"\bi-[0-9a-f]{17}\b"),
        message="Hardcoded AWS EC2 instance ID detected",
        high_confidence=False,
    ),
)

ROOT_IP_RE = re.compile(r"\broot@(\d{1,3}(?:\.\d{1,3}){3})\b")
DOC_TEST_NETS = (
    ipaddress.ip_network("192.0.2.0/24"),
    ipaddress.ip_network("198.51.100.0/24"),
    ipaddress.ip_network("203.0.113.0/24"),
)


def is_placeholder(value: str) -> bool:
    lower = value.lower()
    if any(token in lower for token in PLACEHOLDER_SUBSTRINGS):
        return True
    if "<" in value and ">" in value:
        return True
    if "***" in value or "..." in value or "…" in value:
        # Note: still catch unredacted GitHub PAT prefixes even if followed by "...".
        if not lower.startswith(("github_pat_", "ghp_", "gho_", "ghu_", "ghs_", "ghr_")):
            return True
    return False


def is_test_file(rel: str) -> bool:
    name = Path(rel).name.lower()
    return (
        name.endswith("_test.go")
        or name.endswith("_test.py")
        or name.endswith(".test.ts")
        or name.endswith(".spec.ts")
        or "/test/" in f"/{rel}/"
    )


def is_public_non_doc_ip(raw_ip: str) -> bool:
    try:
        ip = ipaddress.IPv4Address(raw_ip)
    except ValueError:
        return False
    if not ip.is_global:
        return False
    if any(ip in net for net in DOC_TEST_NETS):
        return False
    return True


def check_filename(rel: str) -> list[Finding]:
    name = Path(rel).name.lower()
    if name in ALLOWED_ENV_EXAMPLES:
        return []
    findings: list[Finding] = []
    for rule_id, pattern in FORBIDDEN_FILE_PATTERNS:
        if pattern.search(rel):
            findings.append(
                Finding(
                    path=rel,
                    line=0,
                    rule=rule_id,
                    message=f"Sensitive credential or key file should not be tracked in git ({name})",
                )
            )
    return findings


def scan_text(rel: str, text: str) -> list[Finding]:
    findings: list[Finding] = []
    high_only = rel.startswith(HIGH_CONFIDENCE_ONLY_PREFIXES)
    test_file = is_test_file(rel)

    for lineno, line in enumerate(text.splitlines(), 1):
        if ALLOW_MARKER in line:
            continue

        for rule in RULES:
            if high_only and not rule.high_confidence:
                continue
            if rule.ignore_test_files and test_file:
                continue
            for match in rule.pattern.finditer(line):
                matched = match.group(0)
                if rule.check_placeholder and is_placeholder(matched):
                    continue
                findings.append(
                    Finding(
                        path=rel,
                        line=lineno,
                        rule=rule.rule_id,
                        message=rule.message,
                    )
                )
                break

        if not high_only:
            for match in ROOT_IP_RE.finditer(line):
                if is_public_non_doc_ip(match.group(1)):
                    findings.append(
                        Finding(
                            path=rel,
                            line=lineno,
                            rule="root-public-ip",
                            message="Hardcoded root@<public-ipv4> SSH target detected",
                        )
                    )
                    break

    return findings


def is_binary_bytes(raw: bytes) -> bool:
    return b"\x00" in raw[:8192]


def scan_path(path: Path, rel: str) -> list[Finding]:
    findings = check_filename(rel)
    if rel in SKIP_EXACT or not path.is_file():
        return findings
    try:
        raw = path.read_bytes()
    except OSError:
        return findings
    if is_binary_bytes(raw):
        return findings
    text = raw.decode("utf-8", errors="replace")
    findings.extend(scan_text(rel, text))
    return findings


def tracked_repo_files(repo_root: Path) -> list[tuple[Path, str]]:
    out = subprocess.check_output(
        ["git", "ls-files", "-z"],
        cwd=repo_root,
    )
    items: list[tuple[Path, str]] = []
    for entry in out.split(b"\x00"):
        if not entry:
            continue
        rel = entry.decode("utf-8", errors="surrogateescape")
        items.append((repo_root / rel, rel))
    return items


def collect_targets(args: list[str]) -> list[tuple[Path, str]]:
    if not args:
        return tracked_repo_files(ROOT)
    items: list[tuple[Path, str]] = []
    for raw in args:
        p = Path(raw)
        if not p.exists():
            raise FileNotFoundError(f"target not found: {raw}")
        if p.is_file():
            resolved = p.resolve()
            rel = str(resolved.relative_to(ROOT)) if resolved.is_relative_to(ROOT) else p.name
            items.append((p, rel))
        else:
            for child in sorted(p.rglob("*")):
                if child.is_file():
                    rel = str(child.relative_to(p))
                    items.append((child, rel))
    return items


def run_scan(targets: Iterable[tuple[Path, str]]) -> tuple[int, list[Finding]]:
    scanned = 0
    findings: list[Finding] = []
    for path, rel in targets:
        scanned += 1
        findings.extend(scan_path(path, rel))
    return scanned, findings


def main(argv: list[str] | None = None) -> int:
    args = sys.argv[1:] if argv is None else argv
    try:
        targets = collect_targets(args)
    except FileNotFoundError as exc:
        print(f"secret scan error: {exc}", file=sys.stderr)
        return 2

    scanned, findings = run_scan(targets)
    if findings:
        print("secret scan FAILED — potential secrets or unsafe infrastructure found:", file=sys.stderr)
        for item in findings:
            loc = f"{item.path}:{item.line}" if item.line > 0 else item.path
            print(f"- {loc} [{item.rule}] {item.message}", file=sys.stderr)
        return 1

    print(f"secret scan passed: {scanned} files checked, 0 findings")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
