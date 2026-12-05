"use strict";

const { spawn, execFileSync } = require("child_process");
const crypto = require("crypto");
const fs = require("fs");
const http = require("http");
const net = require("net");
const os = require("os");
const path = require("path");

function getFreePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on("error", reject);
    srv.listen(0, "127.0.0.1", () => {
      const { port } = srv.address();
      srv.close(() => resolve(port));
    });
  });
}

function httpGetRaw(urlStr, hostHeader) {
  return new Promise((resolve, reject) => {
    const u = new URL(urlStr);
    const req = http.request(
      {
        hostname: u.hostname,
        port: u.port,
        path: u.pathname + u.search,
        method: "GET",
        headers: hostHeader ? { Host: hostHeader } : {},
        timeout: 15_000,
      },
      (res) => {
        const chunks = [];
        res.on("data", (c) => chunks.push(c));
        res.on("end", () =>
          resolve({
            status: res.statusCode,
            headers: res.headers,
            body: Buffer.concat(chunks).toString("utf8"),
          })
        );
      }
    );
    req.on("error", reject);
    req.on("timeout", () => {
      req.destroy(new Error("request timeout"));
    });
    req.end();
  });
}

async function waitForHealthz(panelURL, timeoutMs = 15_000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const res = await httpGetRaw(panelURL + "/healthz");
      if (res.status === 200) return;
    } catch (_) {}
    await new Promise((r) => setTimeout(r, 150));
  }
  throw new Error(`woodev daemon did not respond on ${panelURL}/healthz within ${timeoutMs}ms`);
}

async function startIsolatedDaemon() {
  const suffix = crypto.randomBytes(3).toString("hex");
  const projectName = `woodev-test-gemini-e2e-${suffix}`;
  const workspaceDir = fs.mkdtempSync(path.join(os.tmpdir(), `woodev-e2e-${suffix}-`));
  // Make temp workspace traversable (--x) so container site UIDs and nginx UID 101 can traverse sites/<slug>.
  fs.chmodSync(workspaceDir, 0o711);

  // Reuse cached WordPress latest.zip from /tmp if already downloaded to keep E2E fast and reliable.
  const sharedWPZip = "/tmp/woodev-test-wp-latest.zip";
  if (fs.existsSync(sharedWPZip) && fs.statSync(sharedWPZip).size > 100_000) {
    const wpCacheDir = path.join(workspaceDir, "cache", "wp", "latest");
    fs.mkdirSync(wpCacheDir, { recursive: true, mode: 0o750 });
    fs.copyFileSync(sharedWPZip, path.join(wpCacheDir, "wordpress.zip"));
  }

  const [panelPort, httpPort, httpsPort, mailpitPort] = await Promise.all([
    getFreePort(),
    getFreePort(),
    getFreePort(),
    getFreePort(),
  ]);

  const binPath = path.resolve(__dirname, "../../bin/woodev");
  if (!fs.existsSync(binPath)) {
    throw new Error(`compiled woodev binary not found at ${binPath}; run ./scripts/ci-local.sh build first`);
  }

  const socketPath = path.join(workspaceDir, "state", "woodev.sock");
  const panelURL = `http://127.0.0.1:${panelPort}`;
  const logs = [];

  const child = spawn(binPath, ["serve", "--workspace", workspaceDir, "--port", String(panelPort)], {
    env: {
      ...process.env,
      WOODEV_WORKSPACE: workspaceDir,
      WOODEV_SOCKET: socketPath,
      WOODEV_PROJECT_NAME: projectName,
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  child.stdout.on("data", (d) => logs.push(d.toString("utf8")));
  child.stderr.on("data", (d) => logs.push(d.toString("utf8")));

  try {
    await waitForHealthz(panelURL);
  } catch (err) {
    child.kill("SIGKILL");
    throw new Error(`${err.message}\nDaemon logs:\n${logs.join("")}`);
  }

  const tokenPath = path.join(workspaceDir, "state", "bootstrap.token");
  const bootstrapToken = fs.readFileSync(tokenPath, "utf8").trim();

  async function stop() {
    if (!child.killed) {
      child.kill("SIGTERM");
      await new Promise((resolve) => {
        const t = setTimeout(() => {
          try { child.kill("SIGKILL"); } catch (_) {}
          resolve();
        }, 5000);
        child.once("exit", () => { clearTimeout(t); resolve(); });
      });
    }

    // Tear down ONLY this isolated test compose project (never touches user containers or project "woodev").
    const composeFile = path.join(workspaceDir, "generated", "compose", "compose.yaml");
    if (fs.existsSync(composeFile)) {
      try {
        execFileSync(
          "docker",
          ["compose", "-p", projectName, "-f", composeFile, "down", "-v", "--remove-orphans"],
          { stdio: "ignore", timeout: 45_000 }
        );
      } catch (_) {}
    }

    try {
      fs.rmSync(workspaceDir, { recursive: true, force: true });
    } catch (_) {}
  }

  return {
    projectName,
    workspaceDir,
    panelPort,
    httpPort,
    httpsPort,
    mailpitPort,
    panelURL,
    bootstrapToken,
    logs,
    stop,
  };
}

module.exports = { startIsolatedDaemon, httpGetRaw };
