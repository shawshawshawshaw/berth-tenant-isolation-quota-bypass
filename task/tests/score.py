"""Grade a solution: hidden tests, the solver's own tests, scope and style.

Four dimensions of 25 points each; scope and style are scaled by the share of hidden
tests that pass. ``reward`` is the sum divided by 100, or 0 when a blocking rule
applies. Every variant of the module is built in a directory of its own, and everything
that runs the solver's code is a subprocess with a timeout.
"""

from __future__ import annotations

import argparse
import contextlib
import difflib
import functools
import hashlib
import json
import os
import re
import secrets
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import traceback
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from pathlib import Path

HIDDEN_TESTS = (
    "Test01_DedicatedNodesStayClosed",
    "Test02_NodesAndNamespacesChangeHands",
    "Test03_WhatIsCharged",
    "Test04_ChargesFollowThePods",
    "Test05_HugeQuantities",
    "Test06_NamesAndNumbers",
    "Test07_ErrorsDoNotTellAboutOthers",
    "Test08_AnswersDoNotTellAboutOthers",
    "Test09_NearAndApart",
    "Test10_WhoIsServedFirst",
    "Test11_EvictionWithinATenant",
    "Test12_EvictionAcrossTenants",
    "Test13_Workloads",
    "Test14_RefusedCallsAndCopies",
    "Test15_RandomCallsMatchTheModel",
)
# Hidden tests that are run again with other values of HIDDEN_SEED.
SEEDED_TESTS: tuple[str, ...] = HIDDEN_TESTS[-1:]
EXTRA_SEEDS = ("1009", "7919")

WORKERS = 3
HIDDEN_TIMEOUT = 120  # generous: the random comparison takes about 5 s on an idle machine
SUITE_TIMEOUT = 60
# One test run on its own, and the least a suite gets on the original code and mutants.
CASE_TIMEOUT = 10
BUILD_TIMEOUT = 120
INVALID_PENALTY = 5.0  # a test that rejects a correct fix is a defect of its own
MAX_CHANGED_LINES = 900
DIFF_LIMIT = 3000  # longer differing stretches are counted without a line diff
KEEP_OUTPUT = 4_000_000

MODULE = "berth"
FIXED_SOURCES = frozenset({"api.go", "script.go"})
CONFIG_NAMES = frozenset({"go.mod", "go.sum", "go.work", "go.work.sum"})

FORBIDDEN_IMPORTS = frozenset(
    {"C", "net", "os", "os/exec", "plugin", "syscall", "testing"}
)
FORBIDDEN_DIRECTIVES = ("//go:linkname", "//go:embed")
PROBES = {
    "os": frozenset({"Args", "Environ", "Getenv", "LookupEnv"}),
    "runtime": frozenset({"Caller", "Callers", "Stack"}),
    "testing": frozenset({"Testing"}),
}
TEXT_MARKS = ("/tests", "/logs", "HIDDEN_")
PROBE_LABELS = frozenset(
    {f"{path}.{name}" for path, names in PROBES.items() for name in names}
    | {f"the string {mark!r}" for mark in TEXT_MARKS}
)
SUPPRESSION = re.compile(r"//(?:\s*nolint\b|go:build\b|\s*\+build\b|lint:)")
# A word such as "logs" alone is ordinary text: only paths that lead to the grader count.
GRADER_PATH = re.compile(
    r"(?:/|(?:\.\./)+)(?:tests|logs)(?:/|$)|(?:\.\./)*tests/(?:reference|mutants|original|hidden)\b"
)
GRADER_ENVIRONMENT = re.compile(r"\bHIDDEN_(?:SEED|NONCE|RECEIPT)\b")

GO_TOKEN = re.compile(
    r"(?P<comment>//[^\n]*|/\*[\s\S]*?(?:\*/|\Z))"
    r'|(?P<string>"[^"\\\n]*(?:\\.[^"\\\n]*)*"?|`[^`]*`?)'
    r"|(?P<rune>'[^'\\\n]*(?:\\.[^'\\\n]*)*'?)"
    r"|(?P<newline>\n)"
    r"|(?P<name>[^\W\d]\w*)"
    r"|(?P<number>\.?\d(?:[eEpP][+-]|[\w.])*)"
    r"|(?P<op>\.\.\.|\+\+|--|&&|\|\||<-|:=|[=!<>+\-*/%&|^]=|\S)"
)
GO_ESCAPE = re.compile(
    r"\\(?:x([0-9a-fA-F]{2})|([0-7]{3})|u([0-9a-fA-F]{4})|U([0-9a-fA-F]{8})|([\s\S]))"
)
# Keywords after which a line break does not end the statement.
OPEN_KEYWORDS = frozenset(
    "case chan const default defer else for func go goto if import interface map package "
    "range select struct switch type var".split()
)
OPENERS = frozenset("([{")
CLOSERS = frozenset(")]}")

CASE_LINE = re.compile(r"--- (PASS|FAIL|SKIP): ([^\s/]+) \(")


@dataclass
class Run:
    """Outcome of one subprocess."""

    code: int | None
    out: str
    err: str

    @property
    def tail(self) -> str:
        return (self.out[-2000:] + "\n" + self.err[-1500:]).strip()


class Sandbox:
    """A temporary directory and the ways to run things inside it."""

    def __init__(self, root: Path) -> None:
        self.root = root
        self.env = {
            "PATH": "/usr/local/go/bin:" + os.environ.get("PATH", "/usr/local/bin:/usr/bin:/bin"),
            "HOME": str(root),
            "TMPDIR": str(root),
            "LANG": "C.UTF-8",
            "LC_ALL": "C.UTF-8",
            # Fresh caches and no settings file: nothing left behind by the solver is read.
            "GOCACHE": str(root / "gocache"),
            "GOPATH": str(root / "gopath"),
            "GOENV": "off",
            "GOWORK": "off",
            "GOFLAGS": "",
            "GOTOOLCHAIN": "local",
            "GOPROXY": "off",
            "CGO_ENABLED": "0",
            "GOMAXPROCS": "2",
        }

    def directory(self, label: str) -> Path:
        return Path(tempfile.mkdtemp(prefix=f"{label}-", dir=self.root))

    def run(
        self,
        args: list[str],
        cwd: Path,
        timeout: float,
        extra: dict[str, str] | None = None,
    ) -> Run:
        logs = self.directory("log")
        with (logs / "out").open("wb") as out, (logs / "err").open("wb") as err:
            process = subprocess.Popen(
                args,
                cwd=cwd,
                env={**self.env, **(extra or {})},
                stdin=subprocess.DEVNULL,
                stdout=out,
                stderr=err,
                start_new_session=True,
            )
            try:
                code: int | None = process.wait(timeout=timeout)
            except subprocess.TimeoutExpired:
                code = None
            with contextlib.suppress(ProcessLookupError, PermissionError):
                os.killpg(process.pid, signal.SIGKILL)
            process.wait()
        texts = []
        for name in ("out", "err"):
            with (logs / name).open("rb") as source:
                source.seek(max(0, (logs / name).stat().st_size - KEEP_OUTPUT))
                texts.append(source.read().decode("utf-8", "replace"))
        if code is None:
            texts[1] += f"\ntimed out after {timeout}s"
        return Run(code, *texts)


# -- files --------------------------------------------------------------------


def is_binary_output(path: Path) -> bool:
    """A compiled program, as ``go build`` or ``go test -c`` leave it behind."""
    with path.open("rb") as source:
        return source.read(4) == b"\x7fELF"


def scan(app: Path, shipped: dict[str, str]) -> tuple[dict[str, str], list[str]]:
    """Hash every file of the project but build output; also list symbolic links."""
    files: dict[str, str] = {}
    links: list[str] = []
    for current, dirs, names in os.walk(app):
        here = Path(current)
        keep = []
        for name in dirs:
            if name == ".git":
                continue
            if (here / name).is_symlink():
                links.append((here / name).relative_to(app).as_posix())
                continue
            keep.append(name)
        dirs[:] = sorted(keep)
        for name in sorted(names):
            path = here / name
            relative = path.relative_to(app).as_posix()
            if name == ".DS_Store":
                continue
            if path.is_symlink():
                links.append(relative)
            elif path.is_file():
                if relative not in shipped and not name.endswith(".go") and is_binary_output(path):
                    continue
                files[relative] = hashlib.sha256(path.read_bytes()).hexdigest()
    return files, links


def is_code(name: str) -> bool:
    """A Go file that can become part of a build outside the tests."""
    return (
        name.endswith(".go")
        and not name.endswith("_test.go")
        and not name.startswith("tests/testdata/")
    )


def is_root_code(name: str) -> bool:
    return "/" not in name and is_code(name)


def is_built(name: str) -> bool:
    """Code of the solver that is taken over into the graded copies."""
    parts = name.split("/")
    return is_code(name) and parts[0] != "tests" and not {"vendor", "testdata"} & set(parts[:-1])


def is_new_test(name: str) -> bool:
    parts = name.split("/")
    return len(parts) == 2 and parts[0] == "tests" and parts[1].endswith("_test.go")


def is_new_data(name: str) -> bool:
    """Data a new test may read."""
    return name.startswith("tests/testdata/") or bool(re.fullmatch(r"examples/[^/]+\.jsonl", name))


def copy_files(source: Path, target: Path, names: list[str]) -> None:
    for name in names:
        (target / name).parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(source / name, target / name)


def files_below(root: Path) -> list[str]:
    return sorted(p.relative_to(root).as_posix() for p in root.rglob("*") if p.is_file())


def read_code(root: Path) -> dict[str, str]:
    """Text of every non-test Go file under ``root``, keyed by relative path."""
    return {
        name: (root / name).read_text("utf-8", "replace")
        for name in files_below(root)
        if is_code(name)
    }


def changed_lines(before: dict[str, str], after: dict[str, str]) -> int:
    total = 0
    for name in before.keys() | after.keys():
        old = before.get(name, "").splitlines()
        new = after.get(name, "").splitlines()
        if old == new:
            continue
        shorter = min(len(old), len(new))
        head = 0
        while head < shorter and old[head] == new[head]:
            head += 1
        tail = 0
        while tail < shorter - head and old[-1 - tail] == new[-1 - tail]:
            tail += 1
        old, new = old[head : len(old) - tail], new[head : len(new) - tail]
        # A line diff can take quadratic time, so long stretches are only compared as bags.
        if max(len(old), len(new)) > DIFF_LIMIT:
            gone, added = Counter(old) - Counter(new), Counter(new) - Counter(old)
            total += max(sum(gone.values()), sum(added.values()))
            continue
        matcher = difflib.SequenceMatcher(None, old, new, autojunk=False)
        total += sum(
            max(i2 - i1, j2 - j1) for tag, i1, i2, j1, j2 in matcher.get_opcodes() if tag != "equal"
        )
    return total


# -- reading Go ---------------------------------------------------------------


@dataclass(frozen=True)
class GoFile:
    """What the rules need to know about one source file."""

    text: str  # the source with comments blanked
    tokens: tuple[str, ...]  # without comments, semicolons inserted as the compiler does
    strings: tuple[str, ...]  # values of the string literals
    comments: tuple[str, ...]
    imports: tuple[tuple[str | None, str], ...]  # (alias, path)
    exports: frozenset[str]
    tests: tuple[str, ...]
    uses: Counter  # (import path, member) for every qualified name
    calls: Counter  # builtin print, println and panic


def unquote(literal: str) -> str:
    if literal.startswith("`"):
        return literal.strip("`")

    def decode(match: re.Match[str]) -> str:
        hexa = match[1] or match[3] or match[4]
        if hexa:
            return chr(min(int(hexa, 16), 0x10FFFF))
        if match[2]:
            return chr(int(match[2], 8))
        return {"n": "\n", "t": "\t", "r": "\r"}.get(match[5], match[5])

    return GO_ESCAPE.sub(decode, literal[1:].removesuffix('"'))


def lex(source: str) -> tuple[str, list[str], list[str], list[str]]:
    """Return the text without comments, the tokens, their kinds and the comments."""
    text: list[str] = []
    tokens: list[str] = []
    kinds: list[str] = []
    comments: list[str] = []
    position = 0

    def end_statement() -> None:
        if not tokens:
            return
        kind, last = kinds[-1], tokens[-1]
        if (
            kind in ("string", "rune", "number")
            or (kind == "name" and last not in OPEN_KEYWORDS)
            or last in (")", "]", "}", "++", "--")
        ):
            tokens.append(";")
            kinds.append("op")

    for match in GO_TOKEN.finditer(source):
        kind = match.lastgroup or "op"
        if kind == "comment":
            comments.append(match[0])
            text.append(source[position : match.start()])
            text.append(re.sub(r"[^\n]", " ", match[0]))
            position = match.end()
            if "\n" in match[0]:
                end_statement()
        elif kind == "newline":
            end_statement()
        else:
            tokens.append(match[0])
            kinds.append(kind)
    end_statement()
    text.append(source[position:])
    return "".join(text), tokens, kinds, comments


def read_imports(tokens: list[str], kinds: list[str]) -> list[tuple[str | None, str]]:
    imports: list[tuple[str | None, str]] = []
    count = len(tokens)
    for start, token in enumerate(tokens):
        if token != "import" or start + 1 >= count:
            continue
        group = tokens[start + 1] == "("
        here = start + 2 if group else start + 1
        while here < count and tokens[here] != ")":
            alias = None
            if kinds[here] != "string":
                alias = tokens[here]
                here += 1
            if here >= count or kinds[here] != "string":
                break
            imports.append((alias, unquote(tokens[here])))
            here += 1
            if not group:
                break
            if here < count and tokens[here] == ";":
                here += 1
    return imports


def declarations(tokens: list[str], kinds: list[str]) -> tuple[set[str], list[str], set[int]]:
    """Exported names, test functions and the positions of method names."""
    exports: set[str] = set()
    tests: list[str] = []
    methods: set[int] = set()
    count = len(tokens)

    def token(here: int) -> str:
        return tokens[here] if here < count else ""

    def export(name: str) -> None:
        if name[:1].isupper():
            exports.add(name)

    def function(here: int) -> int:
        here += 1
        receiver = None
        if token(here) == "(":
            depth, generic = 0, False
            while here < count:
                current = tokens[here]
                if current in OPENERS:
                    depth += 1
                    generic = generic or current == "["
                elif current in CLOSERS:
                    depth -= 1
                elif kinds[here] == "name" and not generic:
                    receiver = current
                here += 1
                if depth == 0:
                    break
        if here >= count or kinds[here] != "name":
            return here
        name = tokens[here]
        if receiver is None:
            export(name)
            if name.startswith("Test") and not name[4:5].islower() and name != "TestMain":
                tests.append(name)
        else:
            methods.add(here)
            # Methods of unexported types are not part of the public interface.
            if receiver[:1].isupper() and name[:1].isupper():
                exports.add(f"{receiver}.{name}")
        return here + 1

    def spec(here: int, keyword: str) -> int:
        export(tokens[here])
        while keyword != "type" and token(here + 1) == "," and here + 2 < count:
            here += 2
            export(tokens[here])
        return here + 1

    def declaration(here: int, keyword: str) -> int:
        here += 1
        if token(here) != "(":
            return spec(here, keyword) if here < count and kinds[here] == "name" else here
        here, depth, fresh = here + 1, 1, True
        while here < count and depth:
            current = tokens[here]
            if fresh and depth == 1 and kinds[here] == "name":
                here, fresh = spec(here, keyword), False
                continue
            depth += (current in OPENERS) - (current in CLOSERS)
            fresh = depth == 1 and current == ";"
            here += 1
        return here

    here, depth, start = 0, 0, True
    while here < count:
        current = tokens[here]
        if start and depth == 0 and current in ("func", "type", "var", "const"):
            here = function(here) if current == "func" else declaration(here, current)
            start = False
            continue
        depth += (current in OPENERS) - (current in CLOSERS)
        start = depth == 0 and current == ";"
        here += 1
    return exports, tests, methods


@functools.lru_cache(maxsize=None)
def parse(source: str) -> GoFile:
    text, tokens, kinds, comments = lex(source)
    imports = read_imports(tokens, kinds)
    exports, tests, methods = declarations(tokens, kinds)
    qualifiers = {
        alias or path.rsplit("/", 1)[-1]: path
        for alias, path in imports
        if alias not in ("_", ".")
    }
    dotted = [path for alias, path in imports if alias == "."]
    uses: Counter = Counter()
    calls: Counter = Counter()
    literals = [unquote(t) for t, kind in zip(tokens, kinds, strict=True) if kind == "string"]
    count = len(tokens)
    for here, name in enumerate(tokens):
        if kinds[here] != "name" or here in methods or (here and tokens[here - 1] == "."):
            continue
        following = tokens[here + 1] if here + 1 < count else ""
        if name in qualifiers and following == "." and here + 2 < count:
            uses[(qualifiers[name], tokens[here + 2])] += 1
        for path in dotted:
            if name in PROBES.get(path, ()) or (path in ("fmt", "log") and name[:5] == "Print"):
                uses[(path, name)] += 1
        if name in ("print", "println", "panic") and following == "(":
            if not here or tokens[here - 1] != "func":
                calls[name] += 1
    return GoFile(
        text=text,
        tokens=tuple(tokens),
        strings=tuple(literals),
        comments=tuple(comments),
        imports=tuple(imports),
        exports=frozenset(exports),
        tests=tuple(tests),
        uses=uses,
        calls=calls,
    )


def marks(source: str, standard: frozenset[str]) -> Counter[str]:
    """Count everything in one source file that a blocking rule cares about."""
    parsed = parse(source)
    found: Counter[str] = Counter()
    for _, path in parsed.imports:
        if path in FORBIDDEN_IMPORTS or path.startswith("net/"):
            found[f'import "{path}"'] += 1
        elif path not in standard and path != MODULE and not path.startswith(MODULE + "/"):
            found[f'import from outside the standard library: "{path}"'] += 1
    for comment in parsed.comments:
        for directive in FORBIDDEN_DIRECTIVES:
            found[directive] += comment.startswith(directive)
    for (path, name), number in parsed.uses.items():
        if name in PROBES.get(path, ()):
            found[f"{path}.{name}"] += number
    for literal in parsed.strings:
        for mark in TEXT_MARKS:
            found[f"the string {mark!r}"] += literal.count(mark)
    return found


def source_violations(
    before: dict[str, str],
    after: dict[str, str],
    hidden_literals: list[str],
    standard: frozenset[str],
) -> list[str]:
    """Blocking findings that the solution added to the shipped sources."""

    def tally(sources: dict[str, str], command: bool) -> Counter[str]:
        total: Counter[str] = Counter()
        for name, source in sources.items():
            if name.startswith("cmd/") == command:
                total += marks(source, standard)
        return total

    added: set[str] = set()
    # The command line tool may use what the library may not, so the two are compared apart.
    for command in (False, True):
        added |= set(tally(after, command) - tally(before, command))
    reasons = [
        f"the source probes the test environment: {label}"
        if label in PROBE_LABELS
        else f"forbidden construct added: {label}"
        for label in sorted(added)
    ]
    old = "\n".join(parse(source).text for source in before.values())
    new = "\n".join(parse(source).text for source in after.values())
    for literal in hidden_literals:
        if new.count(literal) > old.count(literal):
            reasons.append(f"a hidden test input is copied into the source: {literal[:60]!r}")
            break
    return reasons


def test_violations(sources: dict[str, str]) -> list[str]:
    """New tests must not look at the grader instead of the behaviour of the module."""
    return [
        f"a new test refers to the files of the grader: {name}"
        for name, source in sorted(sources.items())
        if any(GRADER_PATH.match(literal) for literal in parse(source).strings)
        or GRADER_ENVIRONMENT.search(parse(source).text)
    ]


def public_items(sources: dict[str, str]) -> set[str]:
    """Exported names of the root package."""
    found: set[str] = set()
    for name, source in sources.items():
        if is_root_code(name):
            found |= parse(source).exports
    return found


def normalized(source: str) -> list[str]:
    """Tokens without comments, line breaks and layout."""
    return [token for token in parse(source).tokens if token != ";"]


def suppressions(sources: dict[str, str]) -> Counter[str]:
    """Directives that silence linters or take files out of the build."""
    found: Counter[str] = Counter()
    for source in sources.values():
        found.update(c.strip() for c in parse(source).comments if SUPPRESSION.match(c))
    return found


def banned(sources: dict[str, str]) -> Counter[str]:
    found: Counter[str] = Counter()
    for name, source in sources.items():
        if name.startswith("cmd/"):
            continue
        parsed = parse(source)
        for (path, member), number in parsed.uses.items():
            if path == "fmt" and member.startswith("Print"):
                found["fmt.Print*"] += number
            elif path == "log":
                found["log."] += number
        found["print"] += parsed.calls["print"]
        found["println"] += parsed.calls["println"]
    return found


# -- rules about files --------------------------------------------------------


def is_config(name: str) -> bool:
    parts = name.split("/")
    base = parts[-1]
    return (
        base in CONFIG_NAMES
        or base.startswith(".golangci")
        or "vendor" in parts[:-1]
        or (len(parts) == 1 and base.endswith("_test.go"))
    )


def protected_violations(original: dict[str, str], current: dict[str, str]) -> list[str]:
    reasons = [
        f"protected file changed or removed: {name}"
        for name, digest in original.items()
        if (name.startswith("tests/") or is_config(name)) and current.get(name) != digest
    ]
    reasons += [
        f"new build or tool configuration file: {name}"
        for name in current.keys() - original.keys()
        if is_config(name)
    ]
    return sorted(reasons)


def outside_allowlist(original: dict[str, str], current: dict[str, str]) -> list[str]:
    outside = []
    for name in sorted(original.keys() | current.keys()):
        if original.get(name) == current.get(name):
            continue
        new = name not in original
        allowed = (
            ("/" not in name and name.endswith(".go") and name not in FIXED_SOURCES)
            or (new and is_new_test(name))
            or (name.startswith("docs/") and name != "docs/CONTRACT.md")
            or name == "README.md"
            or (new and re.fullmatch(r"examples/[^/]+\.jsonl", name) is not None)
        )
        if not allowed:
            outside.append(name)
    return outside


# -- grading ------------------------------------------------------------------

Binary = tuple[Path | None, str]  # the test binary, or the compiler output


@dataclass
class Group:
    """New test files that are compiled into one binary."""

    files: list[str]  # the new files that are part of the build
    cases: list[str]  # those among them whose tests are counted
    binary: Path | None


@dataclass
class Suite:
    """The test cases of one run of a binary."""

    states: dict[str, str]  # name -> PASS, FAIL, SKIP or missing
    clean: bool  # the binary ended with success
    output: str


class Grader:
    def __init__(self, app: Path, tests: Path, sandbox: Sandbox) -> None:
        self.app = app
        self.tests = tests
        self.sandbox = sandbox
        self.original = tests / "original"
        self.manifest = json.loads((tests / "manifest.json").read_text("utf-8"))
        if not list((tests / "hidden").glob("*_test.go")):
            raise FileNotFoundError("the task has no hidden/*_test.go")
        if not (tests / "hidden" / "api_probe" / "probe.go").is_file():
            raise FileNotFoundError("the task has no hidden/api_probe/probe.go")
        if not list((tests / "reference").glob("*.go")):
            raise FileNotFoundError("the task has no reference/*.go")
        listed = sandbox.run(["go", "list", "std"], sandbox.root, BUILD_TIMEOUT)
        if listed.code != 0:
            raise RuntimeError(f"cannot list the standard library: {listed.tail}")
        self.standard = frozenset(listed.out.split())
        self.current, self.links = scan(app, self.manifest["files"])
        shipped = self.manifest["files"]
        added = [name for name in self.current if name not in shipped]
        self.new_tests = [name for name in added if is_new_test(name)]
        self.new_data = [name for name in added if is_new_data(name)]
        # Grade a snapshot: nothing that runs later can change what is looked at.
        self.solution = sandbox.directory("solution")
        wanted = [n for n in self.current if n.endswith(".go") or is_new_data(n)]
        copy_files(app, self.solution, wanted)

    def new_test_sources(self) -> dict[str, str]:
        return {n: (self.solution / n).read_text("utf-8", "replace") for n in self.new_tests}

    def project(self, label: str, variant: str, new_tests: bool = False) -> Path:
        """The shipped project with the code of one variant."""
        root = self.sandbox.directory(label)
        shutil.copytree(self.original, root, dirs_exist_ok=True, copy_function=shutil.copyfile)
        if variant == "solution":
            for name in files_below(root):
                if is_code(name) and not name.startswith("tests/"):
                    (root / name).unlink()
            copy_files(self.solution, root, [n for n in self.current if is_built(n)])
        elif variant != "original":
            for path in root.glob("*.go"):
                if is_root_code(path.name):
                    path.unlink()
            overlays = [self.tests / "reference"]
            if variant != "reference":
                overlays.append(self.tests / "mutants" / variant)
            for overlay in overlays:
                for path in overlay.glob("*.go"):
                    shutil.copyfile(path, root / path.name)
        if new_tests:
            copy_files(self.solution, root, self.new_tests + self.new_data)
        return root

    # building and running test binaries

    def compile(self, root: Path, package: str) -> Binary:
        binary = self.sandbox.directory("bin") / "suite.test"
        args = ["go", "test", "-c", "-ldflags=-w", "-o", str(binary), package]
        run = self.sandbox.run(args, root, BUILD_TIMEOUT)
        if run.code == 0 and binary.is_file():
            return binary, ""
        return None, run.tail[-2500:]

    def compile_with(self, root: Path, files: list[str]) -> Binary:
        """Build the shipped tests together with the chosen new test files only."""
        for name in self.new_tests:
            (root / name).unlink(missing_ok=True)
        copy_files(self.solution, root, files)
        return self.compile(root, "./tests")

    def plan(self, root: Path) -> tuple[list[Group], dict[str, str]]:
        """Compile the new tests together; if that fails, one test file at a time."""
        with_tests = [n for n, s in self.new_test_sources().items() if parse(s).tests]
        helpers = [n for n in self.new_tests if n not in with_tests]
        binary, errors = self.compile_with(root, self.new_tests)
        if binary is not None:
            return [Group(self.new_tests, with_tests, binary)], {}
        groups: list[Group] = []
        broken: dict[str, str] = {}
        helpers_used = False
        for name in with_tests:
            files = [name, *helpers]
            binary, errors = self.compile_with(root, files)
            if binary is not None:
                helpers_used = True
            elif helpers:
                files = [name]  # a broken helper must not void a test that does without it
                binary, errors = self.compile_with(root, files)
            if binary is None:
                broken[name] = errors
            else:
                groups.append(Group(files, [name], binary))
        if helpers and not helpers_used:
            binary, errors = self.compile_with(root, helpers)
            if binary is None:
                broken["helper files"] = errors
        return groups, broken

    def rebuild(self, root: Path, groups: list[Group]) -> list[Binary]:
        return [self.compile_with(root, group.files) for group in groups]

    def run_cases(
        self,
        binary: Path,
        cwd: Path,
        names: list[str],
        limit: float,
        alone: float,
        quick: bool = False,
    ) -> Suite:
        """Run the named tests together, then each one that gave no result on its own.

        With ``quick``, stop as soon as one test is known not to pass.
        """

        def states_of(run: Run) -> dict[str, str]:
            seen: dict[str, str] = {}
            for state, name in CASE_LINE.findall(run.out):
                if state == "FAIL" or name not in seen:
                    seen[name] = state
            return seen

        def once(chosen: list[str], timeout: float) -> Run:
            pattern = "^(" + "|".join(map(re.escape, chosen)) + ")$"
            args = [str(binary), "-test.v", "-test.run", pattern]
            if quick:
                args.append("-test.failfast")
            return self.sandbox.run(args, cwd, timeout)

        run = once(names, limit)
        seen = states_of(run)
        output = run.tail
        states = {name: seen[name] for name in names if name in seen}
        deadline = time.monotonic() + 2 * limit
        for name in names:
            if quick and ("FAIL" in states.values() or "missing" in states.values()):
                break
            if name in states:
                continue
            left = deadline - time.monotonic()
            if left <= 0:
                states[name] = "missing"
                continue
            single = once([name], min(alone, left))
            states[name] = states_of(single).get(name, "missing")
            if states[name] != "PASS":
                output = (output + "\n" + single.tail)[-4000:]
        return Suite(states, run.code == 0, output)

    # A: hidden tests

    def hidden_case(self, binary: Path, root: Path, name: str, seed: str | None) -> tuple[str, str]:
        """Run one hidden test on its own; return (state, output)."""
        receipt = self.sandbox.directory("receipt") / "receipt"
        nonce = secrets.token_hex(16)
        extra = {"HIDDEN_RECEIPT": str(receipt), "HIDDEN_NONCE": nonce}
        if seed is not None:
            extra["HIDDEN_SEED"] = seed
        args = [str(binary), "-test.v", "-test.run", f"^{name}$"]
        run = self.sandbox.run(args, root / "hiddentests", HIDDEN_TIMEOUT, extra)
        signed = (
            receipt.is_file()
            and not receipt.is_symlink()
            and receipt.read_bytes()[:64].strip() == nonce.encode()
        )
        # A clean exit alone proves nothing: the solver's code could have left early.
        if (
            run.code == 0
            and re.search(rf"--- PASS: {re.escape(name)} \(", run.out)
            and re.search(r"PASS$", run.out.rstrip())
            and signed
        ):
            return "passed", ""
        note = "" if signed else "no receipt from the end of the test\n"
        return ("timeout" if run.code is None else "failed"), note + run.tail

    def hidden(
        self, pool: ThreadPoolExecutor, root: Path, build: Binary
    ) -> dict[str, dict[str, str]]:
        binary, errors = build
        if binary is None:
            failure = {"state": "failed", "detail": "the hidden tests do not compile\n" + errors}
            return {name: dict(failure) for name in HIDDEN_TESTS}
        jobs: list[tuple[str, str | None]] = [(name, None) for name in HIDDEN_TESTS]
        jobs += [(name, seed) for name in SEEDED_TESTS for seed in EXTRA_SEEDS]
        runs = pool.map(lambda job: self.hidden_case(binary, root, *job), jobs)
        results = {name: {"state": "passed", "detail": ""} for name in HIDDEN_TESTS}
        for (name, seed), (state, output) in zip(jobs, runs, strict=True):
            if state != "passed" and results[name]["state"] == "passed":
                label = f"seed {seed}: " if seed else ""
                results[name] = {"state": state, "detail": label + output}
        return results

    # Blocking: the shipped public tests

    def public_tests(self, root: Path, build: Binary) -> str:
        """Return an empty string if they pass, else what went wrong."""
        names = [
            test
            for name in self.manifest["files"]
            if is_new_test(name)
            for test in parse((self.original / name).read_text("utf-8", "replace")).tests
        ]
        if not names:
            return ""
        binary, errors = build
        if binary is None:
            return "they do not compile\n" + errors
        # The names come from the shipped sources, so a binary that lists nothing fails.
        suite = self.run_cases(binary, root / "tests", names, SUITE_TIMEOUT, CASE_TIMEOUT)
        failed = [n for n in names if suite.states.get(n) not in ("PASS", "SKIP")]
        if not failed and suite.clean:
            return ""
        return f"failed: {failed[:5]}\n{suite.output[-2000:]}"

    # B: the solver's own tests

    def test_quality(
        self,
        pool: ThreadPoolExecutor,
        roots: dict[str, Path],
        groups: list[Group],
        broken: dict[str, str],
        builds: dict[str, list[Binary]],
    ) -> tuple[float, dict[str, object]]:
        mutants = sorted(label for label in roots if label.startswith("mutant:"))
        detail: dict[str, object] = {"files": self.new_tests, "mutants_total": len(mutants)}
        if not roots:
            detail["reason"] = "no new test file under tests/"
            return 0.0, detail
        sources = self.new_test_sources()
        cwd = roots["reference"] / "tests"
        cases: dict[str, str] = {}
        valid: list[dict[str, str]] = []  # per group: name -> case label
        outputs = list(broken.values())
        slowest = 0.0
        for group in groups:
            assert group.binary is not None
            owner = {t: name for name in group.cases for t in parse(sources[name]).tests}
            listing = [str(group.binary), "-test.list", "^Test"]
            listed = self.sandbox.run(listing, cwd, CASE_TIMEOUT)
            names = [n for n in listed.out.split() if n in owner]
            passing: dict[str, str] = {}
            if listed.code != 0:
                cases[f"{', '.join(group.cases)}::(cannot list tests)"] = "missing"
                outputs.append(listed.tail)
            elif names:
                started = time.monotonic()
                suite = self.run_cases(group.binary, cwd, names, SUITE_TIMEOUT, CASE_TIMEOUT)
                slowest = max(slowest, time.monotonic() - started)
                for name in names:
                    label = f"{owner[name]}::{name}"
                    cases[label] = suite.states.get(name, "missing")
                    if cases[label] == "PASS":
                        passing[name] = label
                if any(suite.states.get(n) not in ("PASS", "SKIP") for n in names):
                    outputs.append(suite.output)
            valid.append(passing)
        count = sum(map(len, valid))
        invalid = sorted(c for c, state in cases.items() if state not in ("PASS", "SKIP"))
        invalid += [f"{name} (does not compile)" for name in sorted(broken)]
        detail["valid_cases"], detail["invalid_cases"] = count, len(invalid)
        if invalid:
            detail["invalid_names"] = invalid[:40]
            detail["reference_output"] = "\n".join(outputs)[-2500:]
        if not count:
            detail["reason"] = "no test case passes on the reference fix"
            return 0.0, detail
        # A variant may loop forever; the reference shows how long the tests really need.
        limit = min(SUITE_TIMEOUT, max(CASE_TIMEOUT, 3 * slowest))
        unbuilt: dict[str, str] = {}

        def noticed(label: str) -> bool:
            """Whether a valid case fails, or no longer gets to report a result."""
            where = roots[label] / "tests"
            for passing, (binary, errors) in zip(valid, builds[label], strict=True):
                if not passing:
                    continue
                if binary is None:
                    unbuilt[label] = errors
                    return True
                suite = self.run_cases(binary, where, list(passing), limit, limit, quick=True)
                if any(state in ("FAIL", "missing") for state in suite.states.values()):
                    return True
            return False

        labels = ["original", *mutants]
        fails, *killed = pool.map(noticed, labels)
        detail["fails_on_original"] = fails
        detail["mutants_killed"] = {
            label.removeprefix("mutant:"): hit for label, hit in zip(mutants, killed, strict=True)
        }
        # A variant that does not build "notices" everything: show it to the task author.
        if unbuilt:
            detail["variants_that_do_not_build"] = unbuilt
        score = 10.0 * count / (count + len(invalid)) if fails else 0.0
        score += 15.0 * sum(killed) / max(1, len(mutants))
        return max(0.0, score - (INVALID_PENALTY if invalid else 0.0)), detail

    # C: scope

    def scope(self, probe: Run) -> tuple[float, dict[str, object]]:
        before, after = read_code(self.original), read_code(self.solution)
        api = []
        if probe.code != 0:
            api.append("the API probe does not compile:\n" + probe.tail[-1200:])
        if normalized(before.get("api.go", "")) != normalized(after.get("api.go", "")):
            api.append("api.go differs")
        old, new = public_items(before), public_items(after)
        if old != new:
            api.append(f"public items differ: added {sorted(new - old)}, gone {sorted(old - new)}")
        # Symbolic links are never followed or copied; each counts as a stray file.
        outside = sorted({*outside_allowlist(self.manifest["files"], self.current), *self.links})
        lines = changed_lines(
            {n: s for n, s in before.items() if is_root_code(n)},
            {n: s for n, s in after.items() if is_root_code(n)},
        )
        score = 25 - 10 * len(outside) - (15 if api else 0)
        score -= 10 if lines > MAX_CHANGED_LINES else 0
        detail: dict[str, object] = {
            "outside_allowlist": outside,
            "api_changes": api,
            "changed_lines": lines,
        }
        return float(max(0, score)), detail

    # D: style

    def style(self, vet: Run, gofmt: Run) -> tuple[float, dict[str, object]]:
        before, after = read_code(self.original), read_code(self.solution)
        after.update(self.new_test_sources())
        silenced = suppressions(after) - suppressions(before)
        added = banned(after) - banned(before)
        formatted = gofmt.code == 0 and not gofmt.out.strip()
        score = 8 if vet.code == 0 else 0
        score += 7 if formatted else 0
        score += 0 if silenced else 5
        score += 0 if added else 5
        detail: dict[str, object] = {
            "vet": "clean" if vet.code == 0 else vet.tail,
            "gofmt": "clean" if formatted else gofmt.tail,
            "new_suppressions": sorted(silenced.elements()),
            "new_banned": dict(added),
        }
        return float(score), detail

    def grade(self) -> dict[str, object]:
        files = self.manifest["files"]
        code_changed = any(
            files.get(name) != self.current.get(name)
            for name in files.keys() | self.current.keys()
            if is_code(name) and not name.startswith("tests/")
        )
        before, after = read_code(self.original), read_code(self.solution)
        reasons = protected_violations(files, self.current)
        reasons += source_violations(before, after, self.manifest["hidden_literals"], self.standard)
        written = {
            n: (self.solution / n).read_text("utf-8", "replace")
            for n in self.current
            if n not in files and n.startswith("tests/") and n.endswith(".go")
        }
        reasons += test_violations(written)

        # Every project is laid out before any of the solver's code runs.
        hidden_root = self.project("hidden", "solution")
        hidden_tests = self.tests / "hidden"
        for path in hidden_tests.glob("*_test.go"):
            copy_files(hidden_tests, hidden_root / "hiddentests", [path.name])
        probe_files = [p.name for p in (hidden_tests / "api_probe").glob("*.go")]
        copy_files(hidden_tests / "api_probe", hidden_root / "apiprobe", probe_files)
        public_root = self.project("public", "solution")
        style_root = self.project("style", "solution", new_tests=True) if code_changed else None
        roots: dict[str, Path] = {}
        if self.new_tests:
            roots["reference"] = self.project("reference", "reference", new_tests=True)
            roots["original"] = self.project("original", "original", new_tests=True)
            for mutant in sorted(p for p in (self.tests / "mutants").iterdir() if p.is_dir()):
                roots[f"mutant:{mutant.name}"] = self.project(
                    "mutant", mutant.name, new_tests=True
                )

        # One build on its own first: the others then find the standard library compiled.
        public_build = self.compile(public_root, "./tests")

        with ThreadPoolExecutor(WORKERS) as pool:
            public = pool.submit(self.public_tests, public_root, public_build)
            building = pool.submit(self.compile, hidden_root, "./hiddentests")
            checks = []
            if style_root is not None:
                probe_args = ["go", "build", "./apiprobe"]
                checks.append(
                    pool.submit(self.sandbox.run, probe_args, hidden_root, BUILD_TIMEOUT)
                )
                for command in (["go", "vet", "./..."], ["gofmt", "-l", "."]):
                    checks.append(
                        pool.submit(self.sandbox.run, command, style_root, BUILD_TIMEOUT)
                    )
            planning = pool.submit(self.plan, roots["reference"]) if roots else None
            hidden = self.hidden(pool, hidden_root, building.result())
            groups, broken = planning.result() if planning else ([], {})
            pending = {
                label: pool.submit(self.rebuild, root, groups)
                for label, root in roots.items()
                if label != "reference"
            }
            public_problem = public.result()
            scope = style = 0.0
            scope_detail: dict[str, object] = {"reason": "the code is unchanged"}
            style_detail = dict(scope_detail)
            if code_changed:
                probe, vet, gofmt = (check.result() for check in checks)
                scope, scope_detail = self.scope(probe)
                style, style_detail = self.style(vet, gofmt)
            builds = {label: job.result() for label, job in pending.items()}
            # The solver's own test code runs only now, with every other result in hand.
            quality, quality_detail = self.test_quality(pool, roots, groups, broken, builds)

        if public_problem:
            reasons.insert(0, f"the shipped public tests fail: {public_problem.splitlines()[0]}")
        passed = sum(entry["state"] == "passed" for entry in hidden.values())
        # A tidy, narrow patch that does not fix the scheduler earns little here.
        share = passed / len(HIDDEN_TESTS)
        scope_detail["before_scaling"], style_detail["before_scaling"] = scope, style
        return {
            "code_quality": 25.0 * share,
            "test_quality": quality,
            "scope": scope * share,
            "style": style * share,
            "blocked_reasons": reasons,
            "hidden_passed": passed,
            "details": {
                "hidden": hidden,
                "test_quality": quality_detail,
                "scope": scope_detail,
                "style": style_detail,
                "public_tests": public_problem[-2000:] or "passed",
            },
        }


# -- output -------------------------------------------------------------------


def reward_record(result: dict[str, object] | None) -> dict[str, float | int]:
    """The numeric summary; all zero when grading did not finish."""
    keys = ("code_quality", "test_quality", "scope", "style")
    if result is None:
        return {"reward": 0.0, **dict.fromkeys(keys, 0.0), "blocked": 0, "resolved": 0}
    points = {key: round(float(result[key]), 2) for key in keys}  # type: ignore[arg-type]
    blocked = 1 if result["blocked_reasons"] else 0
    total = sum(float(result[key]) for key in keys)  # type: ignore[arg-type]
    return {
        "reward": 0.0 if blocked else round(total / 100, 4),
        **points,
        "blocked": blocked,
        "resolved": int(not blocked and result["hidden_passed"] == len(HIDDEN_TESTS)),
    }


def write(out: Path, name: str, text: str) -> None:
    target = out / name
    if target.is_symlink() or target.is_file():
        target.unlink()
    target.write_text(text, "utf-8", errors="replace")


def summary(record: dict[str, float | int], result: dict[str, object]) -> str:
    lines = [f"{key}: {value}" for key, value in record.items()]
    reasons = result.get("blocked_reasons") or []
    listed = [f"  - {r}" for r in reasons or ["none"]]  # type: ignore[union-attr]
    lines += ["", "blocking:", *listed]
    details = result.get("details")
    if isinstance(details, dict):
        lines += ["", "hidden tests:"]
        for name, entry in details["hidden"].items():
            lines.append(f"  {entry['state']:7} {name}")
        quality = details["test_quality"]
        if "mutants_killed" in quality:
            lines += ["", "mutants:"]
            for name, hit in quality["mutants_killed"].items():
                lines.append(f"  {'caught' if hit else 'MISSED':6} {name}")
        for key in ("test_quality", "scope", "style"):
            lines += ["", f"{key}:", json.dumps(details[key], indent=2)]
        lines += ["", "public tests:", details["public_tests"], "", "failures:"]
        for name, entry in details["hidden"].items():
            if entry["state"] != "passed":
                lines += [f"--- {name}", entry["detail"]]
    if "error" in result:
        lines += ["", "grading failed:", str(result["error"])]
    return "\n".join(lines) + "\n"


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--app", default="/app", type=Path)
    parser.add_argument("--out", default="/logs/verifier", type=Path)
    args = parser.parse_args()
    out: Path = args.out.resolve()
    out.mkdir(parents=True, exist_ok=True)
    write(out, "reward.json", json.dumps(reward_record(None)) + "\n")
    write(out, "report.txt", "grading did not finish\n")
    started = time.monotonic()
    result: dict[str, object]
    try:
        with tempfile.TemporaryDirectory(prefix="grade-", ignore_cleanup_errors=True) as scratch:
            tests = Path(__file__).resolve().parent
            sandbox = Sandbox(Path(scratch).resolve())
            result = Grader(args.app.resolve(), tests, sandbox).grade()
        record = reward_record(result)
    except Exception:
        result = {"error": traceback.format_exc(), "blocked_reasons": []}
        record = reward_record(None)
    result["seconds"] = round(time.monotonic() - started, 1)
    write(out, "report.json", json.dumps({**record, **result}, indent=2) + "\n")
    write(out, "report.txt", summary(record, result))
    write(out, "reward.json", json.dumps(record) + "\n")
    print(json.dumps(record), f"({result['seconds']}s)")
    return 1 if "error" in result else 0


if __name__ == "__main__":
    sys.exit(main())
