# The CP-SAT backup for the judging schedule, as a private Cloud Run service.
# Built from this folder, so it runs the same cpsat.py as a laptop does:
#
#   gcloud run deploy cpsat --source packages/api/scripts/judging-schedule ...
#
# The full command is under "Deploy the CP-SAT service" in docs/judging/scheduler.md.
# Pinned by digest, so a rebuild cannot pick up a changed image. To move to a
# newer 3.12-slim: docker buildx imagetools inspect python:3.12-slim, then paste
# its Digest here.
FROM python:3.12-slim@sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016

# Pinned: cpsat.py asks for ortools>=9.10, and test_cpsat.py passes on this one.
RUN pip install --no-cache-dir --disable-pip-version-check ortools==9.15.6755 \
    && useradd --system --uid 10001 cpsat

WORKDIR /app
COPY cpsat.py server.py ./
USER cpsat

# Search threads for the CP-SAT solver: keep equal to the service's --cpu.
ENV CPSAT_WORKERS=4
# Cloud Run sends PORT. -I leaves PYTHON* variables out, -u keeps the log live.
CMD ["python", "-I", "-u", "server.py"]
