import test from "node:test";
import assert from "node:assert/strict";

import {
  HOME_MODULES,
  HOME_MODULE_LABELS,
  MATERIAL_LINKS,
} from "./home-modules.mjs";

test("presents the six live Home workflow modules in pipeline order", () => {
  assert.deepEqual(
    HOME_MODULES.map(({ label }) => label),
    ["招标情报站", "评标 / 问标", "招标解析", "标书生成", "标书审核", "素材库"],
  );
  assert.deepEqual(
    HOME_MODULES.map(({ step }) => step),
    ["01", "02", "03", "04", "05", "06"],
  );
});

test("exposes active routes for workflow modules and material shortcuts", () => {
  assert.deepEqual(
    HOME_MODULES.filter(({ href }) => href).map(({ label, href, statKey }) => ({
      label,
      href,
      statKey,
    })),
    [
      { label: "招标情报站", href: "/intel", statKey: undefined },
      { label: "评标 / 问标", href: "/bid-ask", statKey: "bid_ask" },
      { label: "招标解析", href: "/bid-analysis", statKey: "bid_analysis" },
      { label: "标书生成", href: "/file-gen", statKey: "bid_generation" },
      { label: "标书审核", href: "/bid-audit", statKey: "bid_review" },
    ],
  );
  assert.deepEqual(MATERIAL_LINKS, [
    { id: "qualification", label: "资质", href: "/material/qualification" },
    { id: "performance", label: "业绩", href: "/material/performance" },
    { id: "personnel", label: "人员", href: "/material/personnel" },
    { id: "product", label: "产品与知产", href: "/material/products" },
    { id: "template", label: "模板", href: "/material/template" },
  ]);
});

test("uses concise labels without deprecated placeholders or codes", () => {
  assert.deepEqual(HOME_MODULE_LABELS, {
    bid_ask: "评标 / 问标",
    bid_analysis: "招标解析",
    bid_generation: "标书生成",
    bid_review: "标书审核",
    material: "素材库",
  });

  const serialized = JSON.stringify(HOME_MODULES);
  assert.doesNotMatch(serialized, /\b(?:AN|GN|RV|MT)\b/);
  assert.doesNotMatch(serialized, /规划中|共享资产|「|」|『|』/);
});
