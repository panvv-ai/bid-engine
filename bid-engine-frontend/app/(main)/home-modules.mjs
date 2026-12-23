export const HOME_MODULES = [
  {
    id: "tender_intelligence",
    step: "01",
    label: "招标情报站",
    shortHint: "全网寻标与订阅提醒",
    href: "/intel",
  },
  {
    id: "bid_ask",
    step: "02",
    label: "评标 / 问标",
    shortHint: "AI 评标与红线问询",
    statKey: "bid_ask",
    unit: "会话",
    href: "/bid-ask",
  },
  {
    id: "bid_analysis",
    step: "03",
    label: "招标解析",
    shortHint: "资格评分与否决风险",
    statKey: "bid_analysis",
    unit: "项目",
    href: "/bid-analysis",
  },
  {
    id: "bid_generation",
    step: "04",
    label: "标书生成",
    shortHint: "目录编排与素材写标",
    statKey: "bid_generation",
    unit: "标书",
    href: "/file-gen",
  },
  {
    id: "bid_review",
    step: "05",
    label: "标书审核",
    shortHint: "合规质量与风险复检",
    statKey: "bid_review",
    unit: "审核",
    href: "/bid-audit",
  },
  {
    id: "material",
    step: "06",
    label: "素材库",
    shortHint: "资质业绩与文档模板",
    statKey: "material",
    unit: "累计",
  },
];

export const HOME_MODULE_LABELS = {
  bid_ask: "评标 / 问标",
  bid_analysis: "招标解析",
  bid_generation: "标书生成",
  bid_review: "标书审核",
  material: "素材库",
};

export const MATERIAL_LINKS = [
  { id: "qualification", label: "资质", href: "/material/qualification" },
  { id: "performance", label: "业绩", href: "/material/performance" },
  { id: "personnel", label: "人员", href: "/material/personnel" },
  { id: "product", label: "产品与知产", href: "/material/products" },
  { id: "template", label: "模板", href: "/material/template" },
];
