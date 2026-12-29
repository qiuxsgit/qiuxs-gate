import { useEffect, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { getTraffic, type TrafficResult } from "./lib/api";

const day = 86400;
const hour = 3600;
const pageSize = 20;

function beijing(seconds: number) {
  return new Date((seconds + 8 * hour) * 1000)
    .toISOString()
    .slice(0, 16)
    .replace("T", " ");
}
function midnight(date: string) {
  const t = Date.parse(date + "T00:00:00+08:00") / 1000;
  return Number.isFinite(t) && beijing(t).slice(0, 10) === date ? t : NaN;
}
function count(value: string | bigint) {
  return BigInt(value).toLocaleString("zh-CN");
}
function share(value: string, total: string) {
  const base = BigInt(total);
  const points = base ? (BigInt(value) * 10000n + base / 2n) / base : 0n;
  return (Number(points) / 100).toFixed(2) + "%";
}

function Trend({
  data,
  from,
  to,
  now,
}: {
  data: TrafficResult;
  from: number;
  to: number;
  now: number;
}) {
  const span = 366 * day;
  const [segment, setSegment] = useState(0);
  const end = to - segment * span;
  const start = Math.max(from, end - span);
  const chart = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (chart.current) chart.current.scrollLeft = chart.current.scrollWidth;
  }, [end]);
  const step = to - from === day ? hour : day;
  const buckets = Array<bigint>(
    Math.ceil((Math.min(end, now + hour) - start) / step),
  ).fill(0n);
  for (const point of data.Trend) {
    const index = Math.floor((point.Hour - start) / step);
    if (index >= 0 && index < buckets.length)
      buckets[index] += BigInt(point.Count);
  }
  const peak = buckets.reduce((max, v) => (v > max ? v : max), 1n);
  const stride = Math.min(4, Math.ceil(buckets.length / 10));
  return (
    <>
      <div
        ref={chart}
        className="trend"
        role="group"
        aria-label={step === hour ? "按小时统计" : "按天统计"}
      >
        <div className="trendScale">
          <span>{count(peak)}</span>
          <span>0</span>
        </div>
        <div className="trendPlot">
          {buckets.map((v, i) => {
            const t = start + step * i;
            const stamp = beijing(t);
            const label = step === hour ? stamp.slice(11) : stamp.slice(0, 10);
            const height =
              v === 0n ? 0 : Math.max(1, Number((v * 1000n) / peak) / 10);
            const title = label + " · " + count(v) + " 次";
            return (
              <div key={t} className="trendColumn" title={title}>
                <svg
                  role="img"
                  aria-label={title}
                  viewBox="0 0 40 100"
                  preserveAspectRatio="none"
                >
                  <rect
                    y={100 - height}
                    width="40"
                    height={height}
                    rx="2"
                    fill={t + step > now ? "#49bca6" : "var(--teal)"}
                  />
                </svg>
                {i % stride === 0 && (
                  <span className={(i / stride) % 2 ? "minorTick" : ""}>
                    {step === hour
                      ? label.slice(0, 2) + "时"
                      : label.slice(5).replace("-", "/")}
                  </span>
                )}
              </div>
            );
          })}
        </div>
      </div>
      {to - from > span && (
        <footer>
          <small>
            趋势区间 {beijing(start).slice(0, 10)} 至{" "}
            {beijing(end - day).slice(0, 10)}
          </small>
          <button
            disabled={start === from}
            onClick={() => setSegment(segment + 1)}
          >
            上一段
          </button>
          <button
            disabled={segment === 0}
            onClick={() => setSegment(segment - 1)}
          >
            下一段
          </button>
        </footer>
      )}
    </>
  );
}

export default function Traffic(): React.ReactElement {
  const [params, setParams] = useSearchParams();
  const app = params.get("appId"),
    rule = params.get("ruleId");
  const page = Number(params.get("page") || 1);
  const search = params.get("search") || "";
  const range = params.get("range") || "1";
  const [clock, setClock] = useState(() => new Date());
  const now = Math.floor(clock.getTime() / 3600000) * hour;
  const today = beijing(now).slice(0, 10);
  const days = range === "7" || range === "30" ? Number(range) : 1;
  const start =
    range === "custom"
      ? params.get("start") || today
      : beijing(now - (days - 1) * day).slice(0, 10);
  const end = range === "custom" ? params.get("end") || today : today;
  const from = midnight(start),
    to = midnight(end) + day;
  const valid =
    ["1", "7", "30", "custom"].includes(range) && from < to && end <= today;
  const endInput = useRef<HTMLInputElement>(null);
  const generation = useRef(0);
  const [busy, setBusy] = useState(false);
  const [response, setResponse] = useState<{
    query: string;
    data?: TrafficResult;
    error?: string;
  }>();
  const q = new URLSearchParams({
    from: String(from),
    to: String(to),
    size: String(pageSize),
    page: String(page),
  });
  if (app) q.set("appId", app);
  if (rule) q.set("ruleId", rule);
  if (search) q.set("search", search);
  const query = q.toString();
  const result = response?.query === query ? response.data : undefined;
  const error = response?.query === query ? response.error : undefined;

  function change(values: Record<string, string | null>) {
    const next = new URLSearchParams(params);
    next.delete("page");
    for (const [k, v] of Object.entries(values)) {
      if (v) next.set(k, v);
      else next.delete(k);
    }
    return next;
  }

  function refresh() {
    setClock(new Date());
  }
  useEffect(() => {
    const timer = setInterval(refresh, 60000);
    return () => clearInterval(timer);
  }, []);
  useEffect(() => {
    if (!valid) return;
    const request = ++generation.current;
    setBusy(true);
    getTraffic(new URLSearchParams(query))
      .then(
        (data) => {
          if (generation.current === request) setResponse({ query, data });
        },
        (e) => {
          if (generation.current === request)
            setResponse({ query, error: String(e) });
        },
      )
      .finally(() => {
        if (generation.current === request) setBusy(false);
      });
    return () => {
      generation.current++;
    };
  }, [query, clock, valid]);

  const all = change({ appId: null, ruleId: null, search: null });
  const parent = change({ ruleId: null, search: null });
  const name = result?.AppCode || app;
  const ruleCounts = new Map<string, number>();
  for (const row of result?.Rows ?? []) {
    if (row.Kind === "rule")
      ruleCounts.set(row.Name, (ruleCounts.get(row.Name) ?? 0) + 1);
  }
  const inProgress = now >= from && now < to;
  return (
    <div className="traffic">
      <section className="panel">
        <header>
          <h1>访问统计</h1>
          <small>北京时间 · 每分钟刷新</small>
          <small className="push">
            最近写入 {result?.WrittenAt ? beijing(result.WrittenAt) : "—"}
          </small>
          <button disabled={busy || !valid} onClick={refresh}>
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.7"
            >
              <path d="M20 10a8 8 0 1 0 0 5M20 4v6h-6" />
            </svg>
            刷新
          </button>
        </header>
        <div className="trafficFilters">
          <div className="ranges">
            {[
              ["1", "今天"],
              ["7", "近 7 天"],
              ["30", "近 30 天"],
              ["custom", "自定义"],
            ].map(([value, label]) => (
              <button
                key={value}
                aria-pressed={range === value}
                onClick={() =>
                  setParams(
                    change({
                      range: value,
                      start: value === "custom" ? start : null,
                      end: value === "custom" ? end : null,
                    }),
                  )
                }
              >
                {label}
              </button>
            ))}
          </div>
          {range === "custom" ? (
            <form
              key={start + end}
              onSubmit={(e) => {
                e.preventDefault();
                const dates = new FormData(e.currentTarget);
                setParams(
                  change({
                    start: String(dates.get("start")),
                    end: String(dates.get("end")),
                  }),
                );
              }}
            >
              <input
                type="date"
                name="start"
                aria-label="开始日期"
                defaultValue={start}
                max={today}
                required
                onChange={(e) => {
                  if (endInput.current)
                    endInput.current.min = e.currentTarget.value;
                }}
              />
              <small>至</small>
              <input
                type="date"
                name="end"
                ref={endInput}
                aria-label="结束日期"
                defaultValue={end}
                min={start}
                max={today}
                required
              />
              <button>应用日期</button>
            </form>
          ) : (
            <small>
              {start}
              {start !== end && " 至 " + end}
            </small>
          )}
        </div>
        <div className="trafficCrumbs">
          {app ? <Link to={"?" + all}>全部应用</Link> : <b>全部应用</b>}
          {app && (
            <>
              <small>›</small>
              {rule ? <Link to={"?" + parent}>{name}</Link> : <b>{name}</b>}
            </>
          )}
          {rule && (
            <>
              <small>›</small>
              <b>{result?.RuleName || rule}</b>
            </>
          )}
        </div>
        {!valid ? (
          <p className="error" role="alert">
            日期范围无效，请重新选择。
          </p>
        ) : error ? (
          <p className="error" role="alert">
            查询失败 · {error}
          </p>
        ) : !result ? (
          <p className="empty">正在查询…</p>
        ) : (
          <>
            {result.Health === "incomplete" && (
              <p className="warn">
                节点状态异常或同步失败，当前数据可能不完整。
              </p>
            )}
            {result.Health === "disabled" && (
              <p className="warn">访问统计已停用，仅显示历史数据。</p>
            )}
            {result.Overflow !== "0" && (
              <p className="warn">
                明细超限，{count(result.Overflow)} 次访问未展开，已计入总量。
              </p>
            )}
            <div className="trafficTotal">
              <small>访问次数</small>
              <strong>{count(result.Total)}</strong>
              {app && (
                <small>
                  占{rule ? name : "全部应用"}{" "}
                  {share(result.Total, result.ParentTotal)}
                </small>
              )}
              <small className="push">
                {to - from === day ? "按小时" : "按天"}统计
              </small>
              {inProgress && (
                <small>
                  <i className="green" />
                  {beijing(now).slice(11, 13)} 时进行中
                </small>
              )}
            </div>
            {result.Total === "0" ? (
              <p className="empty">所选时间暂无访问数据</p>
            ) : (
              <Trend
                key={start + end}
                data={result}
                from={from}
                to={to}
                now={now}
              />
            )}
          </>
        )}
      </section>
      {valid &&
        result &&
        !error &&
        (app && !rule && !result.HasRules ? (
          <p className="panel empty">未配置访问监控规则，仅展示应用总量。</p>
        ) : (
          <section className="panel">
            <header>
              <h3>{rule ? "URL 排行" : app ? "规则分布" : "应用排行"}</h3>
              <small>共 {result.Matched} 项</small>
              {rule && (
                <form
                  className="push"
                  key={search}
                  onSubmit={(e) => {
                    e.preventDefault();
                    setParams(
                      change({
                        search: String(
                          new FormData(e.currentTarget).get("search"),
                        ),
                      }),
                    );
                  }}
                >
                  <input
                    type="search"
                    name="search"
                    placeholder="搜索路径"
                    aria-label="搜索路径"
                    defaultValue={search}
                  />
                  <button>搜索</button>
                </form>
              )}
            </header>
            {!result.Rows.length ? (
              <p className="empty">{search ? "没有匹配的路径" : "暂无排行"}</p>
            ) : (
              <div className="scroll">
                <table>
                  <thead>
                    <tr>
                      <th>排名</th>
                      <th>
                        {rule ? "上游路径" : app ? "监控规则" : "应用编码"}
                      </th>
                      <th>访问次数</th>
                      <th>占比</th>
                    </tr>
                  </thead>
                  <tbody>
                    {result.Rows.map((row, i) => {
                      const percent = share(row.Count, result.Total);
                      return (
                        <tr key={row.ID || row.Name}>
                          <td>{(page - 1) * pageSize + i + 1}</td>
                          <td className={rule ? "mono" : ""}>
                            {row.Kind === "app" || row.Kind === "rule" ? (
                              <Link
                                to={
                                  "?" +
                                  change(
                                    row.Kind === "app"
                                      ? { appId: row.ID }
                                      : { ruleId: row.ID },
                                  )
                                }
                              >
                                {row.Name}
                                {row.Kind === "rule" &&
                                  (ruleCounts.get(row.Name) ?? 0) > 1 &&
                                  ` · ${row.ID.slice(-6)}`}
                              </Link>
                            ) : (
                              row.Name
                            )}
                          </td>
                          <td>{count(row.Count)}</td>
                          <td>
                            <div className="trafficShare">
                              <div>
                                <div style={{ width: percent }} />
                              </div>
                              {percent}
                            </div>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
            {(result.Matched > pageSize || page > 1) && (
              <footer>
                <button
                  disabled={page <= 1}
                  onClick={() => setParams(change({ page: String(page - 1) }))}
                >
                  上一页
                </button>
                <small>第 {page} 页</small>
                <button
                  disabled={page * pageSize >= result.Matched}
                  onClick={() => setParams(change({ page: String(page + 1) }))}
                >
                  下一页
                </button>
              </footer>
            )}
          </section>
        ))}
    </div>
  );
}
