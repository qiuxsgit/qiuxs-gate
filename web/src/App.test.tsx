import { test, expect, vi, afterEach, beforeEach } from "vitest";
import {
  render,
  screen,
  fireEvent,
  cleanup,
  within,
} from "@testing-library/react";
import App from "./App";
beforeEach(() => {
  const apps = ["wallpaper", "orders"].map((Code) => ({
    Name: Code + "应用",
    Code,
    ID: Code,
    Enabled: true,
    Allowed: ["/api"],
    Upstreams: [],
    Routes: [
      {
        Path: "/" + Code,
        Enabled: true,
        Domain: "",
        Header: "",
        Value: "",
        Strip: true,
      },
    ],
  }));
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) =>
      Response.json(
        url === "/api/state"
          ? { Apps: apps, Version: 2, Status: {}, Nodes: [] }
          : init?.method === "POST"
            ? { Secret: "token-only-once" }
            : [],
      ),
    ),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
test("配置按应用切换，新增可同时设置实例和路由", async () => {
  render(<App />);
  fireEvent.click(await screen.findByText("路由配置"));
  expect(screen.getByDisplayValue("/wallpaper")).toBeTruthy();
  fireEvent.click(screen.getByText("orders应用"));
  expect(screen.getByDisplayValue("/orders")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "新增应用" }));
  expect(screen.getByLabelText("上游地址")).toBeTruthy();
  fireEvent.click(screen.getByText("添加实例"));
  expect(screen.getAllByLabelText("实例编码")).toHaveLength(2);
  const modal = within(screen.getByRole("dialog"));
  fireEvent.click(modal.getByText("添加路由"));
  expect(modal.getAllByLabelText("入口域名")).toHaveLength(2);
});
test("关闭签发结果不再显示令牌", async () => {
  render(<App />);
  fireEvent.click(await screen.findByText("部署令牌"));
  fireEvent.click(await screen.findByText("新增令牌"));
  fireEvent.change(screen.getByLabelText("令牌名称"), {
    target: { value: "ci" },
  });
  fireEvent.change(screen.getByLabelText("授权应用"), {
    target: { value: "wallpaper" },
  });
  fireEvent.click(screen.getByText("创建令牌"));
  expect(await screen.findByDisplayValue("token-only-once")).toBeTruthy();
  fireEvent.click(screen.getByText("完成"));
  expect(screen.queryByDisplayValue("token-only-once")).toBeNull();
});
