# The CP-SAT backup for the judging schedule, as a private Cloud Run service.
# Built from this folder, so it runs the same cpsat.py as a laptop does:
#
#   gcloud run deploy cpsat --source packages/api/scripts/judging-schedule ...
#
# The full command is under "Deploy the CP-SAT service" in docs/judging/scheduler.md.
FROM python:3.12-slim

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
