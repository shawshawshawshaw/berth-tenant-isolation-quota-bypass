# python:3.12.8-slim-bookworm, only used as the source of the interpreter that runs the grader
FROM python:3.12.8-slim-bookworm@sha256:2199a62885a12290dc9c5be3ca0681d367576ab7bf037da120e564723292a2f0 AS python

# golang:1.25-bookworm; both images are pinned by digest (multi-arch index)
FROM golang:1.25-bookworm@sha256:3b4a11519ad929d1e1d261a12cff056f0c85b735253d7d861346b9c6f8b36437
COPY --from=python /usr/local/bin/python3.12 /usr/local/bin/python3
COPY --from=python /usr/local/lib/libpython3.12.so.1.0 /usr/local/lib/
COPY --from=python /usr/local/lib/python3.12 /usr/local/lib/python3.12
RUN ldconfig && python3 -c "import json, hashlib, tempfile, subprocess, concurrent.futures"
ENV PYTHONDONTWRITEBYTECODE=1 GOFLAGS=-buildvcs=false GOTOOLCHAIN=local GOPROXY=off CGO_ENABLED=0
WORKDIR /app
COPY app/ /app/

# Fail the build early if the shipped project is not healthy. The cache of this check is
# dropped; only the compiled standard library stays, which shortens every later build.
RUN GOCACHE=/tmp/check sh -c 'go vet ./... && test -z "$(gofmt -l .)" && go test ./...' \
    && rm -rf /tmp/check \
    && go build std
