import { useState } from "react";
import { Link, useLocation, useNavigate, useParams } from "react-router";
import {
  api,
  type Application,
  type State,
  type Upstream,
  type Route,
  type TrafficRule,
} from "./lib/api";
const tabs = [
  ["upstreams", "上游实例"],
  ["routes", "路由配置"],
  ["allowlist", "路径白名单"],
  ["info", "基本信息"],
  ["traffic", "访问监控"],
];
const rule = (): Route => ({
  Domain: "",
  Path: "",
  Header: "",
  Value: "",
  Strip: false,
  Enabled: true,
});
const upstream = (n: number): Upstream => ({
  ID: "",
  Code: "web" + n,
  URL: "",
  Op: 0,
  Drain: 0,
});
function blank(): Application {
  return {
    ID: "",
    Name: "",
    Code: "",
    Revision: 0,
    Enabled: false,
    Allowed: [],
    Upstreams: [upstream(1)],
    Routes: [rule()],
    Failures: 3,
    Cooldown: 10,
    NoRetry: false,
  };
}
type Props = { state: State; refresh: () => Promise<void> };
export default function Applications({ state, refresh }: Props) {
  const { id: selected, tab: section } = useParams();
  const { pathname } = useLocation();
  const navigate = useNavigate();
  const tab = Math.max(
    0,
    tabs.findIndex(([path]) => path === section),
  );
  const [query, setQuery] = useState(""),
    [create, setCreate] = useState(false);
  const apps = state.Apps || [];
  const shown = apps.filter((a) =>
    (a.Name + " " + a.Code).toLowerCase().includes(query.trim().toLowerCase()),
  );
  const active = selected ? apps.find((a) => a.ID === selected) : apps[0];
  const appHref = (id: string) => `/apps/${id}/${tabs[tab][0]}`;
  async function saved(id: string) {
    await refresh();
    setCreate(false);
    setQuery("");
    if (location.pathname === pathname) void navigate(appHref(id));
  }
  return (
    <div className="split">
      <section className="panel list">
        <header>
          <input
            type="search"
            aria-label="搜索应用"
            placeholder="搜索应用名称或编码"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <button
            className="primary plus"
            title="新增应用"
            aria-label="新增应用"
            onClick={() => setCreate(true)}
          >
            ＋
          </button>
        </header>
        <div className="items">
          {shown.map((a) => (
            <Link
              key={a.ID}
              to={appHref(a.ID)}
              className={active?.ID === a.ID ? "active" : ""}
            >
              <strong>{a.Name}</strong>
              <small>{a.Code}</small>
              <i
                className={
                  !a.Enabled
                    ? "grey"
                    : a.Upstreams?.some(
                          (u) => u.Drain || state.Status[u.ID]?.counts?.Cooling,
                        )
                      ? "amber"
                      : "green"
                }
              />
            </Link>
          ))}
        </div>
        {!shown.length && <p className="empty">暂无匹配应用</p>}
      </section>
      {active ? (
        <section className="panel detail">
          <header>
            <h1>{active.Name}</h1>
            <small>{active.Code}</small>
            <span className="push">{active.Enabled ? "已启用" : "已停用"}</span>
          </header>
          <div className="tabs">
            {tabs.map(([path, label], i) => (
              <Link
                key={path}
                to={`/apps/${active.ID}/${path}`}
                className={tab === i ? "current" : ""}
              >
                {label}
              </Link>
            ))}
          </div>
          <Edit
            key={active.ID + "-" + tab}
            app={active}
            state={state}
            tab={tab}
            saved={refresh}
            refresh={refresh}
          />
        </section>
      ) : (
        <section className="panel empty">
          <p>{apps.length ? "未找到应用" : "还没有应用"}</p>
          {apps.length ? (
            <Link to="/apps">返回应用管理</Link>
          ) : (
            <button className="primary" onClick={() => setCreate(true)}>
              创建第一个应用
            </button>
          )}
        </section>
      )}
      {create && (
        <div className="overlay">
          <div className="modal wide" role="dialog" aria-label="新增应用">
            <header>
              <h1>新增应用</h1>
            </header>
            <Edit
              app={blank()}
              tab={-1}
              saved={saved}
              cancel={() => setCreate(false)}
              state={state}
              refresh={refresh}
            />
          </div>
        </div>
      )}
    </div>
  );
}

function Edit({
  app,
  state,
  tab,
  saved,
  cancel,
  refresh,
}: Props & {
  app: Application;
  tab: number;
  saved: (id: string) => Promise<void>;
  cancel?: () => void;
}) {
  const [draft, setDraft] = useState<Application>(),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [note, setNote] = useState("");
  const a = draft || app,
    creating = tab === -1,
    ups = a.Upstreams || [],
    routes = a.Routes || [],
    traffic = a.TrafficRules || [];
  function patch(v: Partial<Application>) {
    setDraft({ ...a, ...v });
    setNote("");
  }
  function editUp(i: number, p: Partial<Upstream>) {
    patch({ Upstreams: ups.map((u, j) => (i === j ? { ...u, ...p } : u)) });
  }
  function editRoute(i: number, p: Partial<Route>) {
    patch({ Routes: routes.map((r, j) => (i === j ? { ...r, ...p } : r)) });
  }
  function editTraffic(i: number, p: Partial<TrafficRule>) {
    patch({
      TrafficRules: traffic.map((r, j) => (i === j ? { ...r, ...p } : r)),
    });
  }
  const stale = !!draft && app.Revision !== draft.Revision;
  async function run(task: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await task();
      setDraft(undefined);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  const row = (u: Upstream, i: number) => {
    const status = state.Status[u.ID];
    const n = status?.counts;
    const online = status?.state === "ONLINE";
    const last =
      online && a.Enabled && ups.filter((x) => x.ID && !x.Drain).length === 1;
    const label = !status
      ? "新增"
      : online
        ? "在线"
        : status.state === "OFFLINE"
          ? "离线"
          : "排空中";
    return (
      <div className="instance" key={u.ID || i}>
        <div className="upFields">
          <label>
            实例编码
            <input
              required
              aria-label="实例编码"
              disabled={!!u.ID}
              value={u.Code}
              onChange={(e) => editUp(i, { Code: e.target.value })}
            />
          </label>
          <label>
            上游地址
            <input
              required
              type="url"
              placeholder="http://192.168.1.10:8080"
              aria-label="上游地址"
              disabled={!!u.ID && status?.state !== "OFFLINE"}
              value={u.URL}
              onChange={(e) => editUp(i, { URL: e.target.value })}
            />
          </label>
          {(!u.ID || status?.state === "OFFLINE") && (
            <button
              className="danger"
              type="button"
              onClick={() =>
                patch({ Upstreams: ups.filter((_, j) => j !== i) })
              }
            >
              移除
            </button>
          )}
        </div>
        {status && (
          <div className="metrics">
            <span>
              <i className={online ? "green" : "amber"} />
              {label}
            </span>
            {n ? (
              <span>
                HTTP {n.HTTP}　WebSocket {n.WS}　SSE {n.SSE}
                {n.Cooling ? "　冷却中" : ""}
              </span>
            ) : (
              <span className="amberText">统计不完整</span>
            )}
            <span
              title={Object.entries(status.nodes)
                .map(
                  ([k, x]) =>
                    k + " · HTTP " + x.HTTP + " WS " + x.WS + " SSE " + x.SSE,
                )
                .join("\n")}
            >
              {Object.keys(status.nodes).length}/{state.Nodes.length} 节点
              {status.allApplied ? "已确认" : "同步中"}
            </span>
            {last ? (
              <small>最后一个在线实例</small>
            ) : (
              <button
                type="button"
                disabled={busy || !!draft}
                onClick={() => {
                  if (
                    confirm(
                      (online
                        ? "摘除后不再分配新请求，已有连接继续处理。"
                        : "请确认实例已经可以接收请求。") +
                        "继续操作 " +
                        u.Code +
                        "？",
                    )
                  )
                    void run(async () => {
                      await api(
                        "apps/" +
                          a.Code +
                          "/upstreams/" +
                          u.Code +
                          (online ? "/drain" : "/online"),
                        "POST",
                        online ? {} : { drainVersion: status.drainVersion },
                      );
                      await refresh();
                    });
                }}
              >
                {online ? "摘除" : "恢复上线"}
              </button>
            )}
          </div>
        )}
      </div>
    );
  };
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void run(async () => {
          const body = {
            ...a,
            Allowed: (a.Allowed || []).map((x) => x.trim()).filter(Boolean),
          };
          const result = await api<Application>("apps", "POST", body);
          await saved(result.ID);
          setNote("已保存 · v" + result.Revision);
        });
      }}
    >
      <fieldset className="fields" disabled={busy}>
        {(creating || tab === 3) && (
          <section>
            <div className="line">
              <h3>基本信息</h3>
              <label className="check">
                <input
                  type="checkbox"
                  checked={a.Enabled}
                  onChange={(e) => patch({ Enabled: e.target.checked })}
                />
                {creating ? "创建后启用" : "启用应用"}
              </label>
            </div>
            <div className="pair">
              <label>
                应用名称
                <input
                  required
                  value={a.Name}
                  onChange={(e) => patch({ Name: e.target.value })}
                />
              </label>
              <label>
                应用编码
                <input
                  required
                  disabled={!creating}
                  value={a.Code}
                  onChange={(e) => patch({ Code: e.target.value })}
                />
              </label>
            </div>
            {tab === 3 && (
              <>
                <div className="pair">
                  <label>
                    连续失败次数
                    <input
                      type="number"
                      min="1"
                      required
                      value={a.Failures}
                      onChange={(e) =>
                        patch({ Failures: Number(e.target.value) })
                      }
                    />
                  </label>
                  <label>
                    冷却时间（秒）
                    <input
                      type="number"
                      min="1"
                      max="86400"
                      required
                      value={a.Cooldown}
                      onChange={(e) =>
                        patch({ Cooldown: Number(e.target.value) })
                      }
                    />
                  </label>
                </div>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={!a.NoRetry}
                    onChange={(e) => patch({ NoRetry: !e.target.checked })}
                  />
                  无请求体的 GET、HEAD 失败时最多切换一次
                </label>
                <button
                  className="danger"
                  type="button"
                  onClick={() => {
                    if (confirm("确认删除 " + a.Name + "？"))
                      void run(async () => {
                        await api(
                          "apps/" + a.ID + "?revision=" + a.Revision,
                          "DELETE",
                        );
                        await saved("");
                      });
                  }}
                >
                  删除应用
                </button>
              </>
            )}
          </section>
        )}
        {(creating || tab === 0) && (
          <section>
            <div className="line">
              <h3>
                上游实例 <small>轮询分配</small>
              </h3>
              <button
                type="button"
                className="link"
                onClick={() => {
                  let i = 1;
                  while (ups.some((u) => u.Code === "web" + i)) i++;
                  patch({ Upstreams: [...ups, upstream(i)] });
                }}
              >
                添加实例
              </button>
            </div>
            {ups.map(row)}
            {!creating && (
              <small>
                摘除后停止分配新请求。所有节点确认排空后，才可改址或移除。
              </small>
            )}
          </section>
        )}
        {(creating || tab === 1) && (
          <section>
            <div className="line">
              <h3>
                路由规则 <small>行内全部匹配，行间任一匹配</small>
              </h3>
              <button
                type="button"
                className="link"
                onClick={() => patch({ Routes: [...routes, rule()] })}
              >
                添加路由
              </button>
            </div>
            {routes.map((r, i) => (
              <div className="route" key={i}>
                {(["Domain", "Path", "Header", "Value"] as const).map(
                  (k, j) => (
                    <label key={k}>
                      {["入口域名", "路径前缀", "请求头名称", "请求头值"][j]}
                      <input
                        placeholder="选填"
                        value={r[k]}
                        onChange={(e) => editRoute(i, { [k]: e.target.value })}
                      />
                    </label>
                  ),
                )}
                <label className="check">
                  <input
                    type="checkbox"
                    checked={r.Strip}
                    onChange={(e) => editRoute(i, { Strip: e.target.checked })}
                  />
                  移除前缀
                </label>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={r.Enabled}
                    onChange={(e) =>
                      editRoute(i, { Enabled: e.target.checked })
                    }
                  />
                  启用
                </label>
                <button
                  className="danger"
                  type="button"
                  onClick={() =>
                    patch({ Routes: routes.filter((_, j) => j !== i) })
                  }
                >
                  移除
                </button>
              </div>
            ))}
          </section>
        )}
        {(creating || tab === 2) && (
          <section>
            <label>
              路径白名单
              <input
                placeholder="/api, /ws"
                value={(a.Allowed || []).join(",")}
                onChange={(e) =>
                  patch({ Allowed: e.target.value.split(/[,，]/) })
                }
              />
            </label>
            <small>
              按转发后的上游路径校验，逗号分隔。留空拒绝全部，填写 / 开放全部。
            </small>
          </section>
        )}
        {(creating || tab === 4) && (
          <section>
            <div className="line">
              <h3>访问监控</h3>
              <button
                className="link"
                type="button"
                onClick={() =>
                  patch({
                    TrafficRules: [
                      ...traffic,
                      {
                        ID: "",
                        Name: "",
                        Mode: "exact",
                        Path: "",
                        Enabled: true,
                      },
                    ],
                  })
                }
              >
                添加监控规则
              </button>
            </div>
            <small>
              按上游路径匹配，忽略查询参数。若路由移除前缀，请填写移除后的路径。
            </small>
            {traffic.map((r, i) => (
              <div className="trafficRule" key={r.ID || i}>
                <label>
                  规则名称
                  <input
                    required
                    placeholder="如 用户信息"
                    value={r.Name}
                    onChange={(e) => editTraffic(i, { Name: e.target.value })}
                  />
                </label>
                <label>
                  匹配方式
                  <select
                    value={r.Mode}
                    onChange={(e) =>
                      editTraffic(i, {
                        Mode: e.target.value as TrafficRule["Mode"],
                      })
                    }
                  >
                    <option value="exact">精确匹配</option>
                    <option value="prefix">前缀匹配</option>
                  </select>
                </label>
                <label className="trafficPath">
                  上游路径
                  <input
                    required
                    placeholder="/api/user/info"
                    value={r.Path}
                    onChange={(e) => editTraffic(i, { Path: e.target.value })}
                  />
                </label>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={r.Enabled}
                    onChange={(e) =>
                      editTraffic(i, { Enabled: e.target.checked })
                    }
                  />
                  启用
                </label>
                <button
                  type="button"
                  className="danger"
                  onClick={() =>
                    patch({ TrafficRules: traffic.filter((_, j) => j !== i) })
                  }
                >
                  移除
                </button>
              </div>
            ))}
            <small>
              请避开含敏感信息的路径。未命中的访问计入「其他」，超限的明细计入对应规则的「未展开」。
            </small>
          </section>
        )}
      </fieldset>
      <footer>
        {error && <span className="error">{error}</span>}
        {stale && <span className="error">配置已更新，请放弃更改后重试</span>}
        <small>{note}</small>
        {cancel ? (
          <button disabled={busy} type="button" onClick={cancel}>
            取消
          </button>
        ) : (
          draft && (
            <button
              type="button"
              onClick={() => {
                setDraft(undefined);
                setError("");
              }}
            >
              放弃更改
            </button>
          )
        )}
        <button
          className="primary"
          type="submit"
          disabled={busy || stale || (!draft && !creating)}
        >
          {creating ? "创建应用" : "保存配置"}
        </button>
      </footer>
    </form>
  );
}
