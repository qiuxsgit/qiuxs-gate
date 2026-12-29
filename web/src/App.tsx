import { useEffect, useState, useCallback, useRef } from "react";
import {
  BrowserRouter,
  Link,
  NavLink,
  Navigate,
  Route,
  Routes,
} from "react-router";
import { api, type State } from "./lib/api";
import Applications from "./Applications";
import Tokens from "./Tokens";
import Traffic from "./Traffic";

const menu = [
  ["/apps", "应用管理"],
  ["/traffic", "访问统计"],
  ["/nodes", "网关节点"],
  ["/tokens/deploy", "部署令牌"],
  ["/tokens/mcp", "MCP 令牌"],
];
const paths = [
  "M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z",
  "M3 3v18h18M8 17v-6M13 17V4M18 17V8",
  "M3 4h18v6H3zM3 14h18v6H3zM7 7h2M7 17h2",
  "M14 14a6 6 0 1 0-4-4L3 17v4h4v-3h3v-3zM16 7h.1",
  "M12 3v4M10 3h4M4 7h16v13H4zM2 12v4M22 12v4M9 12v1M15 12v1M10 17h4",
];
function Brand() {
  return (
    <div className="brand">
      <svg viewBox="0 0 40 40" fill="currentColor">
        <path d="M21 1 4 26h17Z" />
        <path opacity=".6" d="M24 8v18h13Z" />
        <path d="M1 29h38l-7 8H9z" />
      </svg>
      <b>秋渡</b>
      <small>Qiuxs Gate</small>
    </div>
  );
}
export default function App() {
  const [state, setState] = useState<State>(),
    [login, setLogin] = useState(false),
    [error, setError] = useState("");
  const generation = useRef(0);
  const refresh = useCallback(async () => {
    const req = ++generation.current;
    try {
      const result = await api<State>("state");
      if (req === generation.current) {
        setState(result);
        setError("");
      }
    } catch (e) {
      if (req === generation.current) setError(String(e));
    }
  }, []);
  useEffect(() => {
    function reset() {
      generation.current++;
      setState(undefined);
      setLogin(true);
      setError("");
    }
    window.addEventListener("gate:login", reset);
    if (!login) void refresh();
    const timer = login ? undefined : setInterval(refresh, 3000);
    return () => {
      window.removeEventListener("gate:login", reset);
      clearInterval(timer);
    };
  }, [refresh, login]);
  if (login)
    return (
      <main className="signin">
        <form
          onSubmit={async (e) => {
            e.preventDefault();
            try {
              await api("login", "POST", {
                Password: new FormData(e.currentTarget).get("password"),
              });
              setLogin(false);
              setError("");
            } catch {
              setError("登录失败，请检查管理员密码和管理端连接");
            }
          }}
        >
          <Brand />
          <h1>管理员登录</h1>
          <label>
            管理员密码
            <input
              type="password"
              name="password"
              autoComplete="current-password"
              required
              autoFocus
            />
          </label>
          <p className="error">{error}</p>
          <button className="primary">登录</button>
        </form>
      </main>
    );
  if (!state) return <p>{error || "正在加载配置…"}</p>;
  const confirmed = state.Nodes.filter(
    (n) => n.Fresh && n.Version >= state.Version,
  ).length;
  return (
    <BrowserRouter>
      <div className="shell">
        <aside>
          <Brand />
          <nav>
            {menu.map(([href, m], i) => (
              <NavLink
                to={href}
                aria-label={m}
                title={m}
                key={href}
                className={({ isActive }) => (isActive ? "selected" : "")}
              >
                <svg
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="1.7"
                  strokeLinejoin="round"
                >
                  <path d={paths[i]} />
                </svg>
                <span>{m}</span>
              </NavLink>
            ))}
          </nav>
          <Link className="sync" to="/nodes">
            <i
              className={confirmed === state.Nodes.length ? "green" : "amber"}
            />
            {confirmed}/{state.Nodes.length} 已同步 · v{state.Version}
          </Link>
          <button
            className="logout"
            title="退出登录"
            onClick={async () => {
              try {
                await api("logout", "POST");
                window.dispatchEvent(new Event("gate:login"));
              } catch (e) {
                setError(String(e));
              }
            }}
          >
            <b>Q</b>
            <span>管理员　退出登录</span>
          </button>
        </aside>
        <main>
          {error && <p className="error">同步失败 · {error}</p>}
          <Routes>
            <Route
              path="/apps/:id?/:tab?"
              element={<Applications state={state} refresh={refresh} />}
            />
            <Route path="/traffic" element={<Traffic />} />
            <Route
              path="/nodes"
              element={<Nodes state={state} refresh={refresh} />}
            />
            <Route
              path="/tokens/deploy"
              element={<Tokens key="deploy" apps={state.Apps} kind="deploy" />}
            />
            <Route
              path="/tokens/mcp"
              element={<Tokens key="mcp" apps={state.Apps} kind="mcp" />}
            />
            <Route path="*" element={<Navigate to="/apps" replace />} />
          </Routes>
        </main>
      </div>
    </BrowserRouter>
  );
}

function Nodes({
  state,
  refresh,
}: {
  state: State;
  refresh: () => Promise<void>;
}) {
  return (
    <section className="panel">
      <header>
        <h1>网关节点</h1>
        <button onClick={refresh}>刷新</button>
      </header>
      <div className="scroll">
        <table>
          <thead>
            <tr>
              {["节点", "配置版本", "最近心跳", "状态", "操作"].map((k) => (
                <th key={k}>{k}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {state.Nodes.map((n) => (
              <tr key={n.ID}>
                <td className="mono">{n.ID}</td>
                <td>v{n.Version}</td>
                <td>{n.Seen}</td>
                <td>
                  {!n.Fresh
                    ? "失联"
                    : n.Version === state.Version
                      ? "已同步"
                      : "同步中"}
                </td>
                <td>
                  {!n.Fresh && (
                    <button
                      className="danger"
                      onClick={async () => {
                        if (
                          confirm(
                            "仅在确认进程已终止后移除该节点，否则可能误判排空。继续？",
                          )
                        )
                          try {
                            await api("nodes/" + n.ID, "DELETE");
                            await refresh();
                          } catch (e) {
                            alert(e);
                          }
                      }}
                    >
                      移除
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}
