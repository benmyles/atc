PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin
GO ?= go

.PHONY: build install uninstall test offline

build:
	$(GO) build -trimpath -buildvcs=false -o bin/atc ./cmd/atc

install:
	@GO="$(GO)" sh scripts/install.sh install "$(BINDIR)"

uninstall:
	@GO="$(GO)" sh scripts/install.sh uninstall "$(BINDIR)"

test:
	$(GO) vet ./...
	$(GO) test -race ./...

offline:
	python3 -I experiments/native-git.py
	python3 -B experiments/perf/test_perf.py -v
	python3 -B experiments/swarm/test_study.py -v
	python3 -B experiments/swarm/codex_team.py --describe
	cd experiments/swarm && python3 -B -m unittest -v test_meter test_host_stream test_continuation test_observations test_agent_feedback test_public_ripgrep test_public_linters test_cli_sandbox test_study_linux test_ripgrep_rehearsal
	cd experiments/swarm && python3 -B -m unittest discover -s judge -t . -v
