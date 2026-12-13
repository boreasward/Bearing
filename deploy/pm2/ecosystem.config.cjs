// PM2 production template for Investment Assistant (Go + React v4) on macOS / Linux.
//
// Runtime secrets (database URL, dashboard password, external API keys, notification URLs,
// etc.) are NOT placed here. Every service runs with cwd = APP_DIR and automatically loads
// APP_DIR/.env.
//
// Override host-specific paths, addresses, and per-service agent proxy via environment
// variables (e.g. from a git-ignored .local/pm2/ecosystem.config.cjs wrapper) before running
// `pm2 startOrReload <config> --update-env`.

const APP_DIR = process.env.IA_APP_DIR || "/opt/investment-assistant-go";
const RUNTIME_BASE = process.env.IA_RUNTIME_BASE || "/var/lib/investment-assistant";
const LOG_DIR = process.env.IA_LOG_DIR || `${RUNTIME_BASE}/logs`;
const CONFIG_PATH = process.env.IA_CONFIG_PATH || `${RUNTIME_BASE}/config/local.json`;
const BIND_HOST = process.env.IA_BIND_HOST || "127.0.0.1"; // Set to Tailscale IP (e.g. 100.93.79.113) for reverse proxy
const SERVER_PORT = process.env.IA_SERVER_PORT || "8787";
const AGENT_HOME = process.env.IA_HOME || `${RUNTIME_BASE}/home`;
const PI_BIN = process.env.IA_PI_BIN || `${APP_DIR}/bin/pi`;
const PI_DIR = process.env.IA_PI_DIR || "/opt/pi-agent";
const PI_NODE_BIN = process.env.IA_PI_NODE_BIN || "/opt/pi-node/current/bin";
const AGENT_PATH = process.env.IA_PATH || `${PI_NODE_BIN}:/usr/local/bin:/usr/bin:/bin`;
const AGY_BIN = process.env.IA_AGY_BIN || ""; // Optional: path to agy binary (e.g. /Users/<user>/.local/bin/agy)
const AGY_HOME = process.env.IA_AGY_HOME || ""; // Optional: user HOME holding ~/.gemini OAuth / Keychain state
const AGENT_HTTP_PROXY = process.env.IA_AGENT_HTTP_PROXY || ""; // Optional: proxy injected ONLY into ia-agent
const AGENT_HTTPS_PROXY = process.env.IA_AGENT_HTTPS_PROXY || "";
const AGENT_NO_PROXY = process.env.IA_AGENT_NO_PROXY || "";

const commonEnv = {
  TZ: "Asia/Shanghai",
  INVESTMENT_ASSISTANT_RUNTIME_BASE: RUNTIME_BASE,
  INVESTMENT_ASSISTANT_CONFIG: CONFIG_PATH,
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
        HOME: AGENT_HOME,
        INVESTMENT_ASSISTANT_PI_BIN: PI_BIN,
        INVESTMENT_ASSISTANT_PI_DIR: PI_DIR,
        PI_CODING_AGENT_DIR: PI_DIR,
        ...(AGY_BIN ? { INVESTMENT_ASSISTANT_AGY_BIN: AGY_BIN } : {}),
        ...(AGY_HOME ? { INVESTMENT_ASSISTANT_AGY_HOME: AGY_HOME } : {}),
        ...(AGENT_HTTP_PROXY ? { HTTP_PROXY: AGENT_HTTP_PROXY } : {}),
        ...(AGENT_HTTPS_PROXY ? { HTTPS_PROXY: AGENT_HTTPS_PROXY } : {}),
        ...(AGENT_NO_PROXY ? { NO_PROXY: AGENT_NO_PROXY } : {}),
        PATH: AGENT_PATH,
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
        // refuses to start unless the dashboard password is set in .env.
        HERMES_DASHBOARD_ALLOW_PUBLIC: BIND_HOST === "127.0.0.1" ? "0" : "1",
        IA_SERVER_PORT: SERVER_PORT,
        IA_STATIC_DIR: `${APP_DIR}/frontend/dist`,
      },
    },
  ],
};
