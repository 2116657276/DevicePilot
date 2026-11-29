import type { ThemeConfig } from "antd";

export const appTheme: ThemeConfig = {
  token: {
    colorPrimary: "#1C6A62",
    colorInfo: "#1C6A62",
    colorSuccess: "#277A6A",
    colorWarning: "#B96D1B",
    colorError: "#B7474A",
    colorText: "#172435",
    colorTextSecondary: "#4D6074",
    colorTextTertiary: "#62748A",
    colorTextQuaternary: "#647387",
    colorTextPlaceholder: "#647387",
    colorTextDisabled: "#647387",
    colorBorder: "#DCE3EA",
    colorBorderSecondary: "#E8EDF1",
    colorBgLayout: "#F3F5F7",
    colorBgContainer: "#FFFFFF",
    borderRadius: 8,
    borderRadiusLG: 12,
    fontFamily: 'Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", sans-serif',
  },
  components: {
    Button: { controlHeight: 36, fontWeight: 600 },
    Card: { paddingLG: 20 },
    Input: { controlHeight: 38 },
    Menu: { itemBorderRadius: 6 },
  },
};
