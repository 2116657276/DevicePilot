export type DemoProduct = {
  key: string;
  brand: string;
  model: string;
  label: string;
  coverage: string;
  boundary?: boolean;
};

// This is a deliberately small, demo-scoped catalog. It describes the
// coverage boundary shown in the UI; it is not a substitute for the Go model
// catalog or a claim of complete vendor support.
export const DEMO_PRODUCTS: DemoProduct[] = [
  { key: "creality-ender-3-v2", brand: "Creality", model: "Ender-3 V2", label: "Creality · Ender-3 V2", coverage: "完整型号" },
  { key: "creality-cr-10", brand: "Creality", model: "CR-10", label: "Creality · CR-10", coverage: "有限型号" },
  { key: "creality-ender-3-s1", brand: "Creality", model: "Ender-3 S1", label: "Creality · Ender-3 S1", coverage: "有限型号" },
  { key: "elegoo-neptune", brand: "Elegoo", model: "Neptune", label: "Elegoo · Neptune", coverage: "型号族" },
  { key: "unknown-model", brand: "Creality", model: "Unknown-Printer", label: "未知型号（边界演示）", coverage: "需澄清", boundary: true },
  { key: "brand-conflict", brand: "Prusa", model: "Ender-3 V2", label: "品牌冲突（边界演示）", coverage: "转人工", boundary: true },
];
