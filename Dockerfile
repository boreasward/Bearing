FROM python:3.11-slim-bookworm

WORKDIR /app
ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1

COPY requirements.txt .
ARG http_proxy
ARG https_proxy
RUN pip install --no-cache-dir -r requirements.txt

COPY investment_assistant ./investment_assistant
COPY migrations ./migrations
COPY config ./config
COPY web/dist ./web/dist
COPY agent/playbook.md agent/instructions.md ./agent/
RUN chmod -R a+rX /app

CMD ["python", "-m", "investment_assistant.api.server"]
