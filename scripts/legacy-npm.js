"use strict";

// Keep the original npm installation and LaunchAgent path updatable. The
// public package names own separate commands, so both can be installed.
const fs = require("node:fs");
const path = require("node:path");

function prepare(dir) {
  const root = path.resolve(__dirname, "../npm");
  const pkg = JSON.parse(fs.readFileSync(path.join(root, "package.json"), "utf8"));
  if (pkg.name !== "codex-on-lark") throw Error("unexpected package");
  const name = "cc-connect-next";
  fs.mkdirSync(dir);
  for (const file of pkg.files) fs.copyFileSync(path.join(root, file), path.join(dir, file));
  fs.writeFileSync(path.join(dir, "package.json"), JSON.stringify({
    ...pkg, name, bin: { [name]: "run.js" },
    description: "Compatibility updates for existing CC Connect Next installations. For new installs use codex-on-lark.",
  }, null, 2) + "\n");
}
if (require.main === module) prepare(process.argv[2]);
module.exports = { prepare };
