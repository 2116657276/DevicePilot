import { Alert, Button, Card, Empty, Skeleton, Space, Tag, Typography } from "antd";
import type { Device, DeviceDiagnosticCapability } from "../../api/client";
import { displayApiError } from "../../api/client";
import { firmwareLabel } from "./workspaceLabels";

const { Text, Title } = Typography;

export type DeviceContextProps = {
  device?: Device;
  loading: boolean;
  error?: unknown;
  onRetry: () => void;
  capabilities: DeviceDiagnosticCapability[];
  capabilitiesLoading: boolean;
  capabilitiesError?: unknown;
  onRetryCapabilities: () => void;
};

/**
 * Shows the exact device identity and the server-projected capability catalogue.
 * It intentionally does not infer support from the client-side model picker.
 */
export function DeviceContext({
  device,
  loading,
  error,
  onRetry,
  capabilities,
  capabilitiesLoading,
  capabilitiesError,
  onRetryCapabilities,
}: DeviceContextProps) {
  return (
    <Card className="workspace-card context-card" variant="borderless">
      <Text className="header-eyebrow">DEVICE CONTEXT</Text>
      <Title level={4}>设备与覆盖范围</Title>
      {error ? (
        <Alert type="error" showIcon title="设备列表暂时不可用" description={displayApiError(error)} action={<Button size="small" onClick={onRetry}>重试设备列表</Button>} />
      ) : loading ? (
        <Skeleton active title={{ width: "56%" }} paragraph={{ rows: 2, width: ["92%", "68%"] }} />
      ) : !device ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="请先选择或登记一台设备" />
      ) : (
        <Space orientation="vertical" className="full-width" size="middle">
          <div className="registered-device">
            <Text strong>{device.brand} · {device.model}</Text>
            <Text type="secondary">该设备将作为本次诊断范围，系统会在每轮继续核对固件和问题类型。</Text>
          </div>
          <div className="capability-catalog" aria-live="polite">
            <Text strong>当前已发布能力</Text>
            {capabilitiesError ? (
              <Alert type="warning" showIcon title="能力目录暂时不可用" description={displayApiError(capabilitiesError)} action={<Button size="small" onClick={onRetryCapabilities}>重试能力目录</Button>} />
            ) : capabilitiesLoading ? (
              <Skeleton active title={false} paragraph={{ rows: 1, width: "76%" }} />
            ) : capabilities.length > 0 ? (
              <Space wrap>
                {capabilities.map((value) => (
                  <Tag key={value.capabilityId} color={value.riskLevel === "high" ? "red" : value.riskLevel === "medium" ? "gold" : "cyan"}>
                    {value.intentLabel} · {firmwareLabel(value.firmwareFamily)}
                  </Tag>
                ))}
              </Space>
            ) : (
              <Text type="secondary">当前设备尚无已发布能力；仍可提交问题，系统会按范围规则安全转人工。</Text>
            )}
          </div>
        </Space>
      )}
    </Card>
  );
}
