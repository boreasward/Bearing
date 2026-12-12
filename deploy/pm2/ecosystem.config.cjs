// PM2 production template for Investment Assistant (Go + React v4) on Linux / GCP VM.
//
// Secrets (INVESTMENT_ASSISTANT_DATABASE_URL, SERVER_PWD, FRED_API_KEY, Discord webhooks,
// SEC_USER_AGENT, etc.) are NOT placed here. Every service runs with cwd = APP_DIR and
// automatically loads APP_DIR/.env (symlinked to /etc/investment-assistant.env on GCP VM).
//
// Override host-specific paths/addresses via environment variables or edit the constants
// in your deployed copy before `pm2 startOrReload ecosystem.config.cjs --update-env`.

const APP_DIR = process.env.IA_APP_DIR || "/opt/investment-assistant-go";
const RUNTIME_BASE = process.env.IA_RUNTIME_BASE || "/var/lib/investment-assistant";
const LOG_DIR = process.env.IA_LOG_DIR || `${RUNTIME_BASE}/logs`;
const BIND_HOST = process.env.IA_BIND_HOST || "127.0.0.1"; // Set to Tailscale IP on GCP VM (e.g. 100.123.74.78)
const SERVER_PORT = process.env.IA_SERVER_PORT || "8787";
const PI_DIR = process.env.IA_PI_DIR || "/opt/pi-agent";
const PI_NODE_BIN = process.env.IA_PI_NODE_BIN || "/opt/pi-node/current/bin";
const AGY_BIN = process.env.IA_AGY_BIN || ""; // Optional: path to agy binary (e.g. /home/<user>/.local/bin/agy)
const AGY_HOME = process.env.IA_AGY_HOME || ""; // Optional: user HOME holding ~/.gemini OAuth tokens (e.g. /home/<user>)

const commonEnv = {
  TZ: "Asia/Shanghai",
  INVESTMENT_ASSISTANT_RUNTIME_BASE: RUNTIME_BASE,
  INVESTMENT_ASSISTANT_CONFIG: `${RUNTIME_BASE}/config/local.json`,
  IA_MARKETDATA_ADDR: "127.0.0.1:8791",
  IA_RESEARCH_ADDR: "127.0.0.1:8792",
  IA_PORTFOLIO_ADDR: "127.0.0.1:8793",
  IA_AGENT_ADDR: "127.0.0.1:8794",
  IA_SCHEDULER_ADDR: "127.0.0.1:8795",
};

const baseApp = {
  cwd: APP_DIR,
  interpreter: "none",
  exec_mode: "fork",
  instances: 1,
  autorestart: true,
  watch: false,
  max_restarts: 10,
  restart_delay: 3000,
  merge_logs: true,
  time: true,
};

module.exports = {
  apps: [
    {
      ...baseApp,
      name: "ia-marketdata",
      script: `${APP_DIR}/backend/bin/marketdata`,
      out_file: `${LOG_DIR}/pm2-marketdata.out.log`,
      error_file: `${LOG_DIR}/pm2-marketdata.err.log`,
      env: { ...commonEnv },
    },
    {
      ...baseApp,
      name: "ia-research",
      script: `${APP_DIR}/backend/bin/research`,
      out_file: `${LOG_DIR}/pm2-research.out.log`,
      error_file: `${LOG_DIR}/pm2-research.err.log`,
      env: { ...commonEnv },
    },
    {
      ...baseApp,
      name: "ia-portfolio",
      script: `${APP_DIR}/backend/bin/portfolio`,
      out_file: `${LOG_DIR}/pm2-portfolio.out.log`,
      error_file: `${LOG_DIR}/pm2-portfolio.err.log`,
      env: { ...commonEnv },
    },
    {
      ...baseApp,
      name: "ia-agent",
      script: `${APP_DIR}/backend/bin/agent`,
      out_file: `${LOG_DIR}/pm2-agent.out.log`,
      error_file: `${LOG_DIR}/pm2-agent.err.log`,
      // Allow in-flight `agent mcp` tool calls (up to 2 minutes drainGrace) to finish writing
      // audit rows instead of killing the entire process tree on restart.
      kill_timeout: 150000,
      treekill: false,
      env: {
        ...commonEnv,
        HOME: `${RUNTIME_BASE}/home`,
        INVESTMENT_ASSISTANT_PI_BIN: `${APP_DIR}/bin/pi`,
        INVESTMENT_ASSISTANT_PI_DIR: PI_DIR,
        PI_CODING_AGENT_DIR: PI_DIR,
        ...(AGY_BIN ? { INVESTMENT_ASSISTANT_AGY_BIN: AGY_BIN } : {}),
        ...(AGY_HOME ? { INVESTMENT_ASSISTANT_AGY_HOME: AGY_HOME } : {}),
        PATH: `${PI_NODE_BIN}:/usr/local/bin:/usr/bin:/bin`,
      },
    },
    {
      ...baseApp,
      name: "ia-scheduler",
      script: `${APP_DIR}/backend/bin/scheduler`,
      out_file: `${LOG_DIR}/pm2-scheduler.out.log`,
      error_file: `${LOG_DIR}/pm2-scheduler.err.log`,
      env: { ...commonEnv },
    },
    {
      ...baseApp,
      name: "ia-gateway",
      script: `${APP_DIR}/backend/bin/gateway`,
      out_file: `${LOG_DIR}/pm2-gateway.out.log`,
      error_file: `${LOG_DIR}/pm2-gateway.err.log`,
      env: {
        ...commonEnv,
        HERMES_DASHBOARD_HOST: BIND_HOST,
        // Required when BIND_HOST is non-loopback (e.g. Tailscale IP); gateway still
        // refuses to start unless SERVER_PWD / HERMES_DASHBOARD_PASSWORD is set in .env.
        HERMES_DASHBOARD_ALLOW_PUBLIC: BIND_HOST === "127.0.0.1" ? "0" : "1",
        IA_SERVER_PORT: SERVER_PORT,
        IA_STATIC_DIR: `${APP_DIR}/frontend/dist`,
      },
    },
  ],
};
