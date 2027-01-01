"""Application-independent inputs and observations, kept on the grader host."""

from dataclasses import dataclass, field


@dataclass(frozen=True)
class Case:
    name: str
    group: int
    args: tuple[str, ...]
    stdin: bytes = b""
    files: dict[str, bytes] = field(default_factory=dict)
    links: dict[str, str] = field(default_factory=dict)
    history: tuple[str, ...] = ()
    env: dict[str, str] = field(default_factory=dict)
    cwd: str = "."
    codes: tuple[int, ...] = (0,)


@dataclass(frozen=True)
class Result:
    code: int
    stdout: bytes
    stderr: bytes
