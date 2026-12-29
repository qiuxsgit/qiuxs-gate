import { test, expect, vi, afterEach, beforeEach } from "vitest";
import {
  render,
  screen,
  fireEvent,
  cleanup,
  act,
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
  history.replaceState(null, "", "/");
  vi.unstubAllGlobals();
});
test("侧栏和同步入口支持刷新、后退和前进", async () => {
  const view = render(<App />);
  fireEvent.click(await screen.findByText("部署令牌"));
  await screen.findByRole("heading", { name: "部署令牌" });
  expect(location.pathname).toBe("/tokens/deploy");
  fireEvent.click(screen.getByText(/已同步/));
  await screen.findByRole("heading", { name: "网关节点" });
  expect(location.pathname).toBe("/nodes");
  view.unmount();
  render(<App />);
  await screen.findByRole("heading", { name: "网关节点" });
  history.back();
  await screen.findByRole("heading", { name: "部署令牌" });
  history.forward();
  await screen.findByRole("heading", { name: "网关节点" });
});
test("直接打开 MCP 令牌链接，登录后仍显示目标页面", async () => {
  history.replaceState(null, "", "/tokens/mcp");
  vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 401 }));
  render(<App />);
  fireEvent.change(await screen.findByLabelText("管理员密码"), {
    target: { value: "test" },
  });
  fireEvent.click(screen.getByText("登录"));
  await screen.findByRole("heading", { name: "MCP 令牌" });
});
test("筛选列表不切换地址指定的应用，后退时按地址恢复详情", async () => {
  history.replaceState(null, "", "/apps/orders/routes");
  render(<App />);
  await screen.findByDisplayValue("/orders");
  fireEvent.change(screen.getByLabelText("搜索应用"), {
    target: { value: "wall" },
  });
  expect(screen.getByDisplayValue("/orders")).toBeTruthy();
  fireEvent.click(screen.getByText("wallpaper应用"));
  await screen.findByDisplayValue("/wallpaper");
  history.back();
  await screen.findByDisplayValue("/orders");
});
test("已删除应用的链接不会打开其他应用的配置", async () => {
  history.replaceState(null, "", "/apps/missing/routes");
  render(<App />);
  await screen.findByText("未找到应用");
  expect(screen.queryByLabelText("路径前缀")).toBeNull();
});
test("配置按应用切换，新增可同时设置实例和路由", async () => {
  const view = render(<App />);
  fireEvent.click(await screen.findByText("路由配置"));
  await screen.findByDisplayValue("/wallpaper");
  fireEvent.click(screen.getByText("orders应用"));
  await screen.findByDisplayValue("/orders");
  expect(location.pathname).toBe("/apps/orders/routes");
  view.unmount();
  render(<App />);
  await screen.findByDisplayValue("/orders");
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

test("部署令牌可从指定应用切换到全部应用，包含新增应用", async () => {
  render(<App />);
  fireEvent.click(await screen.findByText("部署令牌"));
  fireEvent.change(await screen.findByLabelText("按应用筛选"), {
    target: { value: "orders" },
  });
  fireEvent.click(screen.getByText("新增令牌"));
  fireEvent.change(screen.getByLabelText("令牌名称"), {
    target: { value: "ci" },
  });
  const all = screen.getByRole("option", { name: "全部应用（含新增）" });
  fireEvent.change(screen.getByLabelText("授权应用"), {
    target: { value: all.getAttribute("value") },
  });
  fireEvent.click(screen.getByText("创建令牌"));
  expect(await screen.findByText("ci · 全部应用（含新增）")).toBeTruthy();
  expect(fetch).toHaveBeenCalledWith(
    "/api/tokens",
    expect.objectContaining({
      method: "POST",
      body: JSON.stringify({ Kind: "deploy", Name: "ci", Apps: [], All: true }),
    }),
  );
});

test("签发期间授权范围保持不变", async () => {
  render(<App />);
  fireEvent.click(await screen.findByText("MCP 令牌"));
  fireEvent.click(await screen.findByText("签发 MCP 令牌"));
  fireEvent.change(screen.getByLabelText("令牌名称"), {
    target: { value: "ops" },
  });
  fireEvent.click(screen.getByLabelText("全部应用"));
  vi.mocked(fetch).mockImplementationOnce(() => new Promise(() => {}));
  fireEvent.click(screen.getByText("确认签发"));
  expect(screen.getByLabelText("指定应用").matches(":disabled")).toBe(true);
});
test("慢保存不能切走用户新选中的应用", async () => {
  render(<App />);
  fireEvent.click(await screen.findByText("路由配置"));
  fireEvent.change(await screen.findByLabelText("路径前缀"), {
    target: { value: "/updated" },
  });
  let finish!: (r: Response) => void;
  vi.mocked(fetch).mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
  );
  fireEvent.click(screen.getByText("保存配置"));
  fireEvent.click(screen.getByText("orders应用"));
  await screen.findByDisplayValue("/orders");
  await act(async () =>
    finish(Response.json({ ID: "wallpaper", Revision: 3 })),
  );
  expect(screen.queryByDisplayValue("/orders")).toBeTruthy();
});
