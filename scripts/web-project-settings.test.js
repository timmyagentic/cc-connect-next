const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { pathToFileURL } = require("node:url");

const webRoot = path.join(__dirname, "..", "web", "src");

async function loadAllowFromHelpers() {
  const modPath = path.join(webRoot, "pages", "Projects", "platformAllowFrom.js");
  return import(pathToFileURL(modPath).href);
}

test("multi-bot same-type allow_from with different values stays read-only and does not block unrelated saves", async () => {
  const { buildPlatformAllowFromGroups, buildDirtyPlatformAllowFromPatch } = await loadAllowFromHelpers();

  const groups = buildPlatformAllowFromGroups([
    { type: "feishu", allow_from: "ou_alpha" },
    { type: "feishu", allow_from: "ou_beta" },
    { type: "lark", allow_from: "ou_lark" },
  ]);

  assert.equal(groups.length, 2);
  assert.equal(groups[0].type, "feishu");
  assert.equal(groups[0].count, 2);
  assert.equal(groups[0].editable, false);
  assert.equal(groups[0].conflicting, true);
  assert.deepEqual(groups[0].entries, [
    { index: 1, allowFrom: "ou_alpha" },
    { index: 2, allowFrom: "ou_beta" },
  ]);
  assert.equal(groups[1].type, "lark");
  assert.equal(groups[1].editable, true);
  assert.equal(groups[1].initialValue, "ou_lark");

  // Unchanged save omits platform_allow_from completely so unrelated settings succeed.
  assert.equal(
    buildDirtyPlatformAllowFromPatch(groups, { feishu: "*", lark: "ou_lark" }),
    undefined,
  );

  // Editing only the non-conflicting lark group patches only lark, never feishu.
  assert.deepEqual(
    buildDirtyPlatformAllowFromPatch(groups, { feishu: "*", lark: "ou_lark,ou_other" }),
    { lark: "ou_lark,ou_other" },
  );
});

test("single or uniform-ACL platform allow_from only emits dirty edits", async () => {
  const { buildPlatformAllowFromGroups, buildDirtyPlatformAllowFromPatch } = await loadAllowFromHelpers();

  const groups = buildPlatformAllowFromGroups([
    { type: "feishu", allow_from: "ou_same" },
    { type: "feishu", allow_from: " ou_same " },
  ]);

  assert.equal(groups.length, 1);
  assert.equal(groups[0].editable, true);
  assert.equal(groups[0].conflicting, false);
  assert.equal(groups[0].count, 2);

  assert.equal(buildDirtyPlatformAllowFromPatch(groups, { feishu: "ou_same" }), undefined);
  assert.deepEqual(
    buildDirtyPlatformAllowFromPatch(groups, { feishu: "ou_same,ou_second" }),
    { feishu: "ou_same,ou_second" },
  );
});

test("Web QR setup flows explicitly pass create vs add mode", () => {
  const projectList = fs.readFileSync(path.join(webRoot, "pages", "Projects", "ProjectList.tsx"), "utf8");
  const projectDetail = fs.readFileSync(path.join(webRoot, "pages", "Projects", "ProjectDetail.tsx"), "utf8");
  const setupQR = fs.readFileSync(path.join(webRoot, "pages", "Projects", "PlatformSetupQR.tsx"), "utf8");

  assert.match(projectList, /<PlatformSetupQR[\s\S]*mode="create"/);
  assert.match(projectDetail, /<PlatformSetupQR[\s\S]*mode="add"/);
  assert.match(setupQR, /setupFeishuSave\(\{[\s\S]*\bmode,/);
});

test("multi-bot allow_from hint has translations in every shipped Web locale", () => {
  const localesDir = path.join(webRoot, "i18n", "locales");
  const files = fs.readdirSync(localesDir).filter((f) => f.endsWith(".json"));
  assert.ok(files.length > 0);
  for (const file of files) {
    const data = JSON.parse(fs.readFileSync(path.join(localesDir, file), "utf8"));
    const hint = data?.projects?.platformAccessMultiBotHint;
    assert.equal(typeof hint, "string", `${file} missing projects.platformAccessMultiBotHint`);
    assert.ok(hint.includes("{{platform}}"), `${file} hint must preserve {{platform}} placeholder`);
  }
});
