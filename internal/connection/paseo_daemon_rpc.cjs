"use strict";
const fs = require("node:fs");
const { randomUUID } = require("node:crypto");
const { createRequire } = require("node:module");
const { join } = require("node:path");
const { pathToFileURL } = require("node:url");

async function main() {
  const archive = process.argv[1];
  const req = JSON.parse(fs.readFileSync(0, "utf8"));
  if (req.verb !== "probe") throw Error();
  const from = createRequire(join(archive, "node_modules", "@getpaseo", "cli", "package.json"));
  const version = JSON.parse(fs.readFileSync(join(archive, "node_modules", "@getpaseo", "client", "package.json"), "utf8")).version;
  const { createHostClient } = await import(pathToFileURL(from.resolve("@getpaseo/client/node")).href);
  const { readLocalCredentialForTarget } = await import(pathToFileURL(from.resolve("@getpaseo/server/daemon-control")).href);
  const client = createHostClient(req.endpoint, {
    clientId: randomUUID(), clientType: "cli", appVersion: version,
    localCredential: () => readLocalCredentialForTarget(req.root, req.endpoint) ?? undefined,
    reconnect: { enabled: false },
  });
  try {
    await client.connect();
    const owner = client.getLastServerInfoMessage();
    if (owner?.serverId !== req.server_id || typeof owner.version !== "string" ||
        !/^[!-~]{1,128}$/.test(owner.version) || (req.version && owner.version !== req.version) ||
        typeof client.deleteAgent !== "function") throw Error();
    const present = async () => {
      const result = await client.fetchAgent({agentId:req.agent_id});
      if (result === null) return false;
      if (result?.agent?.id !== req.agent_id || result.agent.provider !== req.provider) throw Error();
      return true;
    };
    const found = await present();
    process.stdout.write(JSON.stringify({present:found, version:owner.version}));
  } finally {
    await client.close();
  }
}
main().catch(() => { process.exitCode = 1; });
