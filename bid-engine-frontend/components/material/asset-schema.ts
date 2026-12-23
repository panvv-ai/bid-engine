export type MaterialAssetType =
  | "qualification"
  | "performance"
  | "personnel"
  | "product"
  | "template";

export interface AssetFieldSpec {
  key: string;
  label: string;
  placeholder: string;
  target: "valid_from" | "valid_to" | "contract_amount" | "project_date" | "attr";
  inputType?: "text" | "date" | "number";
}

export interface AssetTypeConfig {
  type: MaterialAssetType;
  label: string;
  routePrefix: string;
  requireFileOnCreate: boolean;
  supportsExpiryFilter: boolean;
  subTypes: string[];
  fields: AssetFieldSpec[];
}

export const ASSET_TYPE_CONFIGS: Record<MaterialAssetType, AssetTypeConfig> = {
  qualification: {
    type: "qualification",
    label: "企业资质",
    routePrefix: "/material/qualification",
    requireFileOnCreate: true,
    supportsExpiryFilter: true,
    subTypes: ["营业执照", "管理体系认证", "行业资质许可", "信用与财务证明", "荣誉奖项"],
    fields: [
      { key: "cert_number", label: "证书编号", placeholder: "如 00124Q312345R0M", target: "attr" },
      { key: "issuing_authority", label: "发证机关", placeholder: "如 中国质量认证中心", target: "attr" },
      { key: "cert_level", label: "资质等级", placeholder: "如 一级 / 甲级 / 高新技术企业", target: "attr" },
      { key: "valid_from", label: "有效期起", placeholder: "YYYY-MM-DD", target: "valid_from", inputType: "date" },
      { key: "valid_to", label: "有效期止", placeholder: "YYYY-MM-DD（到期前 30 天自动预警）", target: "valid_to", inputType: "date" },
    ],
  },
  performance: {
    type: "performance",
    label: "企业业绩",
    routePrefix: "/material/performance",
    requireFileOnCreate: true,
    supportsExpiryFilter: false,
    subTypes: ["信息化软件", "系统集成", "工程建设", "运维与技术服务", "货物设备采购"],
    fields: [
      { key: "client_name", label: "甲方 / 客户名称", placeholder: "如 XX 市大数据管理局", target: "attr" },
      { key: "industry", label: "所属行业", placeholder: "如 智慧水务 / 政务 / 医疗", target: "attr" },
      { key: "contract_amount", label: "合同金额（元）", placeholder: "如 3850000 或 385万", target: "contract_amount" },
      { key: "project_date", label: "签订 / 验收日期", placeholder: "YYYY-MM-DD", target: "project_date", inputType: "date" },
    ],
  },
  personnel: {
    type: "personnel",
    label: "核心人员",
    routePrefix: "/material/personnel",
    requireFileOnCreate: false,
    supportsExpiryFilter: true,
    subTypes: ["项目经理", "技术负责人", "系统架构师", "实施工程师", "安全专家", "售后运维经理"],
    fields: [
      { key: "person_name", label: "人员姓名", placeholder: "如 张伟", target: "attr" },
      { key: "title", label: "职称 / 执业资格", placeholder: "如 高级工程师 / 信息系统项目管理师 / 一级建造师", target: "attr" },
      { key: "work_years", label: "从业年限", placeholder: "如 10 年", target: "attr" },
      { key: "education", label: "学历与专业", placeholder: "如 硕士 · 计算机科学与技术", target: "attr" },
      { key: "social_security_status", label: "社保缴纳说明", placeholder: "如 本单位连续缴纳满 3 年", target: "attr" },
      { key: "valid_to", label: "证书 / 社保有效期止", placeholder: "YYYY-MM-DD", target: "valid_to", inputType: "date" },
    ],
  },
  product: {
    type: "product",
    label: "产品与知产",
    routePrefix: "/material/products",
    requireFileOnCreate: false,
    supportsExpiryFilter: true,
    subTypes: ["软件著作权", "发明专利", "CMA/CNAS检测报告", "原厂授权函", "软件产品", "硬件设备"],
    fields: [
      { key: "brand", label: "品牌 / 厂商", placeholder: "如 自研 / 华为 / 浪潮", target: "attr" },
      { key: "model", label: "型号 / 版本号", placeholder: "如 V3.5 / Atlas 800", target: "attr" },
      { key: "cert_no", label: "登记号 / 报告编号", placeholder: "如 2025SR0123456", target: "attr" },
      { key: "test_org", label: "检测机构 / 授权方", placeholder: "如 国家软件评测中心", target: "attr" },
      { key: "valid_to", label: "报告 / 授权有效期止", placeholder: "YYYY-MM-DD", target: "valid_to", inputType: "date" },
    ],
  },
  template: {
    type: "template",
    label: "标书模板",
    routePrefix: "/material/template",
    requireFileOnCreate: true,
    supportsExpiryFilter: false,
    subTypes: ["完整标书范本", "商务函件模板", "技术方案模板"],
    fields: [
      { key: "industry", label: "适用行业", placeholder: "如 政府信息化 / 工程施工 / 物流运输", target: "attr" },
    ],
  },
};

export function formatAmountCN(yuan?: number | null): string {
  if (yuan === undefined || yuan === null || !Number.isFinite(yuan) || yuan <= 0) {
    return "";
  }
  if (yuan >= 1e8) {
    return `${(yuan / 1e8).toFixed(2).replace(/\.00$/, "")} 亿元`;
  }
  if (yuan >= 1e4) {
    return `${(yuan / 1e4).toFixed(2).replace(/\.00$/, "")} 万元`;
  }
  return `${yuan.toLocaleString("zh-CN")} 元`;
}
