# Runs in the cluster after every install and upgrade. Build context: repository root.
FROM python:3.13-alpine
LABEL org.opencontainers.image.source=https://github.com/alex-sviridov/rootenv
# pip is not needed at run time, and its bundled libraries have vulnerabilities.
RUN apk upgrade --no-cache && \
    pip install --no-cache-dir pyyaml==6.0.3 && \
    pip uninstall -y --root-user-action=ignore pip
WORKDIR /app
COPY scripts/*.py ./
COPY labs/definitions ./definitions
USER 65532
ENV PYTHONUNBUFFERED=1
CMD ["sh", "-c", "python service-account.py && python labs-sync.py definitions"]
