#!/usr/bin/env node
// Launcher for the graphlume binary.
//
// The binary is not downloaded at install time: there is no install script.
// Each supported platform has its own package (@sutrakam/graphlume-<os>-<cpu>)
// holding the release binary, listed here as an optional dependency with
// "os" and "cpu" fields, so npm, pnpm and yarn install only the one this
// machine can run. This script finds it and runs it with the same arguments,
// standard streams and exit status, so `graphlume serve` works as an MCP
// stdio server through `npx`.
"use strict";

const { spawn } = require("node:child_process");
const fs = require("node:fs");
const path = require("node:path");

const SUPPORTED = ["darwin-arm64", "darwin-x64", "linux-arm64", "linux-x64", "win32-arm64", "win32-x64"];

function binaryPath(platform, arch) {
  const target = `${platform}-${arch}`;
  if (!SUPPORTED.includes(target)) {
    throw new Error(
      `graphlume has no npm package for ${target}. Supported: ${SUPPORTED.join(", ")}.\n` +
        "Other installers: https://github.com/sutrakam/graphlume/blob/main/docs/getting-started/installation.md"
    );
  }
  const pkg = `@sutrakam/graphlume-${target}`;
  const exe = platform === "win32" ? "graphlume.exe" : "graphlume";
  try {
    return require.resolve(`${pkg}/bin/${exe}`);
  } catch {
    throw new Error(
      `${pkg} is not installed. It is an optional dependency of @sutrakam/graphlume, ` +
        "so an install with --no-optional, --omit=optional or ignore-optional skips it. " +
        "Install again without that setting, or add the package directly."
    );
  }
}

function main() {
  let bin;
  try {
    bin = binaryPath(process.platform, process.arch);
  } catch (err) {
    process.stderr.write(`graphlume: ${err.message}\n`);
    return process.exit(1);
  }
  // A package manager that unpacks without modes (some caches do) leaves the
  // binary unexecutable; restore the bit rather than fail.
  if (process.platform !== "win32") {
    try {
      fs.accessSync(bin, fs.constants.X_OK);
    } catch {
      try {
        fs.chmodSync(bin, 0o755);
      } catch {
        // Reported by spawn below.
      }
    }
  }

  const child = spawn(bin, process.argv.slice(2), { stdio: "inherit", windowsHide: true });
  // SIGTERM and SIGHUP sent to this process (an MCP client stopping the
  // server) are passed on, so the binary shuts down cleanly instead of being
  // orphaned. Ctrl-C in a terminal already reaches the binary, which is in the
  // same process group; passing SIGINT on as well would deliver it twice, so
  // this process only waits for the binary to exit.
  const forward = ["SIGTERM", "SIGHUP"];
  for (const sig of forward) {
    process.on(sig, () => {
      if (child.exitCode === null && child.signalCode === null) child.kill(sig);
    });
  }
  process.on("SIGINT", () => {});
  child.on("error", (err) => {
    process.stderr.write(`graphlume: could not run ${bin}: ${err.message}\n`);
    process.exit(1);
  });
  child.on("exit", (code, signal) => {
    if (signal) {
      for (const sig of [...forward, "SIGINT"]) process.removeAllListeners(sig);
      process.kill(process.pid, signal);
      return;
    }
    process.exit(code === null ? 1 : code);
  });
}

if (require.main === module) {
  main();
}

module.exports = { binaryPath, SUPPORTED };
