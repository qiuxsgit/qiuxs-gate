import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { BrowserRouter, Link } from "react-router";
import App from "./App";
import Traffic from "./Traffic";
import type { TrafficResult } from "./lib/api";

const day = 86400;
const midnight = Date.parse("2026-12-29T00:00:00+08:00") / 1000;
const empty: TrafficResult = {
  Total: "0",
  ParentTotal: "0",
  Overflow: "0",
  Trend: [],
  Rows: [],
  AppCode: "",
  RuleName: "",
  Matched: 0,
  WrittenAt: null,
  Health: "ok",
  HasRules: false,
};
function result(data: Partial<TrafficResult>) {
  return Response.json({ ...empty, ...data });
}
function mount(search = "") {
  history.replaceState(null, "", "/traffic" + search);
  return render(
    <BrowserRouter>
      <Traffic />
    </BrowserRouter>,
  );
}
function query() {
  return new URL(vi.mocked(fetch).mock.lastCall![0] as string, location.origin)
    .searchParams;
}
beforeEach(() => {
  vi.setSystemTime((midnight + 3600 * 10) * 1000);
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => result({})),
  );
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  history.replaceState(null, "", "/");
});

test("同页重名规则显示短 ID 并分别下钻，唯一名称保持原样", async () => {
  vi.mocked(fetch).mockResolvedValueOnce(
    result({
      Total: "10",
      HasRules: true,
      Matched: 3,
      Rows: [
        { Kind: "rule", ID: "oldABCDEF", Name: "用户", Count: "6" },
        { Kind: "rule", ID: "newGHIJKL", Name: "用户", Count: "3" },
        { Kind: "rule", ID: "orders", Name: "订单", Count: "1" },
      ],
    }),
  );
  mount("?appId=a1");
  expect(await screen.findByRole("link", { name: "订单" })).toBeTruthy();
  for (const [name, id] of [
    ["用户 · ABCDEF", "oldABCDEF"],
    ["用户 · GHIJKL", "newGHIJKL"],
  ]) {
    const link = screen.getByRole<HTMLAnchorElement>("link", { name });
    expect(new URL(link.href).searchParams.get("ruleId")).toBe(id);
  }
});

test("访问统计逐层下钻", async () => {
  vi.mocked(fetch).mockImplementation(async (url) => {
    const q = new URL(String(url), location.origin).searchParams;
    if (q.has("ruleId"))
      return result({
        Total: "6",
        ParentTotal: "10",
        Overflow: "1",
        AppCode: "商城",
        RuleName: "用户",
        Matched: 1,
        Rows: [{ Kind: "path", ID: "", Name: "/api/user", Count: "5" }],
      });
    if (q.has("appId"))
      return result({
        Total: "10",
        ParentTotal: "50",
        AppCode: "商城",
        HasRules: true,
        Matched: 2,
        Rows: [
          { Kind: "rule", ID: "r1", Name: "用户", Count: "6" },
          { Kind: "other", ID: "", Name: "其他", Count: "4" },
        ],
      });
    return result({
      Total: "50",
      Matched: 1,
      WrittenAt: midnight + 3600 * 10,
      Trend: [{ Hour: midnight, Count: "50" }],
      Rows: [{ Kind: "app", ID: "a1", Name: "商城", Count: "10" }],
    });
  });
  mount();
  const mall = await screen.findByRole("link", { name: "商城" });
  expect(query().get("from")).toBe(String(midnight));
  expect(query().get("to")).toBe(String(midnight + day));
  expect(screen.getByText(/最近写入.*10:00/)).toBeTruthy();
  expect(screen.getByText(/10 时进行中/)).toBeTruthy();
  expect(screen.getByTitle("09:00 · 0 次")).toBeTruthy();
  expect(screen.queryByTitle("11:00 · 0 次")).toBeNull();
  fireEvent.click(mall);
  expect(await screen.findByText("60.00%")).toBeTruthy();
  expect(query().get("appId")).toBe("a1");
  expect(screen.getByText("其他")).toBeTruthy();
  expect(screen.queryByRole("link", { name: "其他" })).toBeNull();
  fireEvent.click(screen.getByRole("link", { name: "用户" }));
  expect(await screen.findByText("/api/user")).toBeTruthy();
  expect(screen.getByText("83.33%")).toBeTruthy();
  expect(location.search).toContain("ruleId=r1");
  expect(screen.getByText(/1 次.*未展开/)).toBeTruthy();
  expect(screen.queryByRole("cell", { name: "未展开" })).toBeNull();
  fireEvent.click(screen.getByRole("link", { name: "商城" }));
  await screen.findByText("其他");
  expect(query().has("ruleId")).toBe(false);
  fireEvent.click(screen.getByRole("link", { name: "全部应用" }));
  await screen.findByRole("link", { name: "商城" });
  expect(query().has("appId")).toBe(false);
});

test("按北京时间汇总近 7 天、近 30 天和自定义区间，保留大整数精度", async () => {
  vi.mocked(fetch).mockImplementation(async () =>
    result({
      Total: "9007199254740993",
      Trend: [
        { Hour: midnight, Count: "9007199254740992" },
        { Hour: midnight + 3600, Count: "1" },
      ],
    }),
  );
  mount();
  await screen.findByText("9,007,199,254,740,993");
  fireEvent.click(screen.getByText("近 7 天"));
  await screen.findByTitle("2026-12-29 · 9,007,199,254,740,993 次");
  expect(query().get("from")).toBe(String(midnight - 6 * day));
  fireEvent.click(screen.getByText("近 30 天"));
  await screen.findByTitle("2026-11-30 · 0 次");
  expect(query().get("from")).toBe(String(midnight - 29 * day));
  fireEvent.click(screen.getByText("自定义"));
  fireEvent.change(screen.getByLabelText("开始日期"), {
    target: { value: "2026-12-02" },
  });
  fireEvent.change(screen.getByLabelText("结束日期"), {
    target: { value: "2026-12-03" },
  });
  fireEvent.click(screen.getByText("应用日期"));
  await screen.findByTitle("2026-12-02 · 0 次");
  expect(query().get("from")).toBe(String(midnight - 27 * day));
  expect(query().get("to")).toBe(String(midnight - 25 * day));
  expect(location.search).toContain("2026-12-03");
});

test("搜索路径保留规则总数，翻页后新搜索回到首页", async () => {
  vi.mocked(fetch).mockImplementation(async (url) => {
    const q = new URL(String(url), location.origin).searchParams;
    return result({
      Total: "100",
      ParentTotal: "200",
      Matched: 21,
      Rows: [
        {
          Kind: "path",
          ID: "",
          Name: q.get("page") === "2" ? "/page2" : "/page1",
          Count: "4",
        },
      ],
    });
  });
  mount("?appId=a1&ruleId=r1&search=abc");
  await screen.findByText("/page1");
  fireEvent.click(screen.getByText("下一页"));
  await screen.findByText("/page2");
  expect(query().get("search")).toBe("abc");
  fireEvent.change(screen.getByLabelText("搜索路径"), {
    target: { value: "/a+b" },
  });
  fireEvent.click(screen.getByText("搜索"));
  await screen.findByText("/page1");
  expect(query().get("search")).toBe("/a+b");
  expect(screen.getByText("4.00%")).toBeTruthy();
});

test("无规则时仅显示应用总量和趋势", async () => {
  vi.mocked(fetch).mockResolvedValueOnce(
    result({
      AppCode: "商城",
      Total: "2",
      ParentTotal: "4",
      Matched: 1,
      Rows: [{ ID: "", Name: "其他", Kind: "other", Count: "2" }],
    }),
  );
  mount("?appId=a1");
  expect(await screen.findByText(/未配置访问监控规则/)).toBeTruthy();
  expect(screen.queryByText("其他")).toBeNull();
  expect(screen.queryByRole("table")).toBeNull();
});

test("查询失败后手动刷新，区分缺失、停用、空数据与零分母", async () => {
  vi.mocked(fetch)
    .mockResolvedValueOnce(new Response("busy", { status: 503 }))
    .mockResolvedValueOnce(result({ Health: "incomplete" }))
    .mockResolvedValueOnce(result({ Health: "disabled" }));
  mount("?appId=a1&ruleId=r1");
  await screen.findByText(/查询失败/);
  fireEvent.click(screen.getByText("刷新"));
  await screen.findByText(/数据可能不完整/);
  expect(screen.getByText(/暂无访问数据/)).toBeTruthy();
  expect(screen.getByText(/占.*0.00%/)).toBeTruthy();
  fireEvent.click(screen.getByText("刷新"));
  await screen.findByText(/统计已停用/);
});

test("旧响应不会覆盖新应用", async () => {
  let finish!: (response: Response) => void;
  vi.mocked(fetch)
    .mockReturnValueOnce(
      new Promise((resolve) => {
        finish = resolve;
      }),
    )
    .mockResolvedValueOnce(
      result({
        AppCode: "订单",
        Total: "1",
        Rows: [{ Kind: "path", ID: "", Name: "/api/orders", Count: "1" }],
      }),
    );
  history.replaceState(null, "", "/traffic?appId=a1&ruleId=r1");
  render(
    <BrowserRouter>
      <Link to="?appId=a2&ruleId=r2">订单</Link>
      <Traffic />
    </BrowserRouter>,
  );
  fireEvent.click(screen.getByText("订单"));
  await screen.findByText("/api/orders");
  await act(async () =>
    finish(
      result({
        Total: "2",
        Rows: [{ Kind: "path", ID: "", Name: "/api/old", Count: "2" }],
      }),
    ),
  );
  expect(screen.queryByText("/api/old")).toBeNull();
  expect(screen.getByText("/api/orders")).toBeTruthy();
});

test("看板卸载停止刷新，跨北京时间午夜自动更新今天", async () => {
  vi.useFakeTimers();
  vi.setSystemTime((midnight - 30) * 1000);
  const view = mount();
  expect(query().get("from")).toBe(String(midnight - day));
  await act(async () => vi.advanceTimersByTimeAsync(60_000));
  expect(query().get("from")).toBe(String(midnight));
  expect(fetch).toHaveBeenCalledTimes(2);
  view.unmount();
  await vi.advanceTimersByTimeAsync(60_000);
  expect(fetch).toHaveBeenCalledTimes(2);
});

test.each([
  "range=abc",
  "range=custom&start=bad&end=2026-12-29",
  "range=custom&start=2027-01-02&end=2027-01-03",
  "range=custom&start=2026-12-02&end=2026-12-01",
])("无效日期链接可切回今天 %s", async (search) => {
  mount("?" + search);
  expect(await screen.findByText(/日期范围无效/)).toBeTruthy();
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText("今天"));
  await screen.findByText(/暂无访问数据/);
});

test("超长区间从最近一段逐日查看，切换分段保留所选区间的总量和排行", async () => {
  vi.mocked(fetch).mockResolvedValueOnce(
    result({
      Total: "10",
      Trend: [
        { Hour: midnight - 366 * day, Count: "2" },
        { Hour: midnight - 366 * day + 3600, Count: "1" },
        { Hour: midnight - 365 * day, Count: "4" },
        { Hour: midnight, Count: "3" },
      ],
      Matched: 1,
      Rows: [{ Kind: "app", ID: "a1", Name: "商城", Count: "10" }],
    }),
  );
  mount("?range=custom&start=2025-12-28&end=2026-12-29");
  await screen.findByText(/2025-12-29 至 2026-12-29/);
  expect(query().get("from")).toBe(String(midnight - 366 * day));
  expect(query().get("to")).toBe(String(midnight + day));
  expect(screen.getByTitle("2025-12-29 · 4 次")).toBeTruthy();
  expect(screen.getByTitle("2026-12-28 · 0 次")).toBeTruthy();
  expect(screen.getByTitle("2026-12-29 · 3 次")).toBeTruthy();
  expect(screen.getAllByRole("img")).toHaveLength(366);
  expect(screen.getByText("下一段").hasAttribute("disabled")).toBe(true);
  fireEvent.click(screen.getByText("上一段"));
  expect(screen.getByTitle("2025-12-28 · 3 次")).toBeTruthy();
  expect(screen.getAllByRole("img")).toHaveLength(1);
  expect(screen.getByText("上一段").hasAttribute("disabled")).toBe(true);
  expect(screen.getAllByText("10")).toHaveLength(2);
  expect(screen.getByRole("link", { name: "商城" })).toBeTruthy();
  fireEvent.click(screen.getByText("下一段"));
  expect(screen.getByTitle("2025-12-29 · 4 次")).toBeTruthy();
  expect(fetch).toHaveBeenCalledTimes(1);
});

test("侧栏打开看板，三秒配置刷新不触发统计查询", async () => {
  vi.useFakeTimers();
  history.replaceState(null, "", "/nodes");
  vi.mocked(fetch).mockImplementation(async (url) =>
    url === "/api/state"
      ? Response.json({ Apps: [], Nodes: [], Version: 1, Status: {} })
      : result({}),
  );
  await act(async () => {
    render(<App />);
  });
  await act(async () => {
    fireEvent.click(screen.getByRole("link", { name: "访问统计" }));
  });
  expect(location.pathname).toBe("/traffic");
  const trafficCalls = () =>
    vi
      .mocked(fetch)
      .mock.calls.filter(([url]) => String(url).startsWith("/api/traffic?"))
      .length;
  await act(async () => vi.advanceTimersByTimeAsync(59000));
  expect(trafficCalls()).toBe(1);
  await act(async () => vi.advanceTimersByTimeAsync(1000));
  expect(trafficCalls()).toBe(2);
  fireEvent.click(screen.getByRole("link", { name: "网关节点" }));
  await act(async () => vi.advanceTimersByTimeAsync(60000));
  expect(trafficCalls()).toBe(2);
});
