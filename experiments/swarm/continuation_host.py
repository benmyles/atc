"""Compatibility entry point for historical continuation tooling.

The standard Trial now owns sandbox reservations, Mix isolation, packaging,
and same-environment evidence inspection. New teams need no monkey-patching.
Keep the original imports available for archived-plan audit and rehearsals.
"""

import contextlib

import codex_team
import study_host
from study_host import NAMES, ReservedPaths, Trial, identity

__all__ = ["NAMES", "ReservedPaths", "Trial", "identity", "installed", "study_host"]


@contextlib.contextmanager
def installed():
    """Adapt only the older offline fixture transport to the original API."""
    import study_control

    original = study_control.Trial
    if issubclass(original, Trial):
        yield
        return
    submit = codex_team.submit
    active = None

    class Registered(original):
        def __init__(self, *args, **kwargs):
            nonlocal active
            super().__init__(*args, **kwargs)
            self.reserved = ReservedPaths(self.root)
            active = self

        def package(self, selector, target, output, case):
            if selector is package:
                selector = submit
            return self.reserved.package(selector, target, output, case)

    def package(target, output, case):
        if active is None:
            raise ValueError("Missing continuation fixture")
        return active.package(submit, target, output, case)

    try:
        study_control.Trial, codex_team.submit = Registered, package
        yield
    finally:
        study_control.Trial, codex_team.submit = original, submit
