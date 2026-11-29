import type { WorkOrder } from "../../api/client";

export type WorkspaceStreamState = "idle" | "connected" | "fallback";

export function streamLabel(value: WorkspaceStreamState): string {
  return value === "connected" ? "流已连接" : value === "fallback" ? "历史补偿中" : "尚未连接";
}

export function workOrderStatus(value: WorkOrder["status"]): string {
  return { submitted: "已提交", assigned: "已分派", processing: "处理中", resolved: "已解决", closed: "已关闭", draft: "草稿", cancelled: "已取消", rejected: "已拒绝", reopened: "已重新打开" }[value] ?? value;
}

export function firmwareLabel(value: string): string {
  return { klipper: "Klipper", marlin: "Marlin", prusa_buddy: "Prusa Buddy" }[value] ?? value;
}
