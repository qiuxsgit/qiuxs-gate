import { useCallback, useEffect, useState } from "react";
import { api, type Token, type Application } from "./lib/api";
export default function Tokens({
  apps,
  kind,
}: {
  apps: Application[];
  kind: "deploy" | "mcp";
}) {
  const [tokens, setTokens] = useState<Token[]>([]),
    [query, setQuery] = useState(""),
    [filter, setFilter] = useState(""),
    [status, setStatus] = useState("");
  const [create, setCreate] = useState(false),
    [revoke, setRevoke] = useState<Token>(),
    [secret, setSecret] = useState(""),
    [name, setName] = useState(""),
    [all, setAll] = useState(false),
    [ids, setIds] = useState<string[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [copy, setCopy] = useState("复制令牌");
  const mcp = kind === "mcp",
    title = mcp ? "MCP 令牌" : "部署令牌";
  const load = useCallback(async () => {
    try {
      setTokens(await api<Token[]>("tokens"));
    } catch (e) {
      setError(String(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  const scope = (t: Pick<Token, "All" | "Apps">) =>
    t.All
      ? "全部应用（含新增）"
      : t.Apps.map(
          (id) => apps.find((a) => a.ID === id)?.Name || "已删除应用",
        ).join("、");
  const list = tokens.filter(
    (t) =>
      t.Kind === kind &&
      (!status || Boolean(t.Revoked) === (status === "revoked")) &&
      (!filter || t.All || t.Apps.includes(filter)) &&
      (t.Name + " " + t.Suffix)
        .toLowerCase()
        .includes(query.trim().toLowerCase()),
  );
  const close = () => {
    setCreate(false);
    setRevoke(undefined);
    setSecret("");
    setError("");
  };
  async function submit() {
    setBusy(true);
    setError("");
    try {
      if (revoke) {
        await api("tokens/" + revoke.ID, "DELETE");
        close();
      } else {
        const result = await api<{ Secret: string }>("tokens", "POST", {
          Kind: kind,
          Name: name.trim(),
          Apps: all ? [] : ids,
          All: all,
        });
        setSecret(result.Secret);
        setQuery("");
        setFilter("");
        setStatus("");
      }
      await load();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  const opts = apps.map((a) => (
    <option key={a.ID} value={a.ID}>
      {a.Name}
    </option>
  ));
  return (
    <section className="panel tokens">
      <header>
        <h1>{title}</h1>
        <input
          type="search"
          placeholder="搜索令牌名称或尾号"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <select
          aria-label="按应用筛选"
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        >
          <option value="">全部应用</option>
          {opts}
        </select>
        <select
          aria-label="按状态筛选"
          value={status}
          onChange={(e) => setStatus(e.target.value)}
        >
          <option value="">全部状态</option>
          <option value="active">有效</option>
          <option value="revoked">已吊销</option>
        </select>
        <button
          className="primary push"
          onClick={() => {
            setName("");
            setAll(false);
            setIds(filter ? [filter] : []);
            setCreate(true);
            setError("");
            setCopy("复制令牌");
          }}
        >
          {mcp ? "签发 MCP 令牌" : "新增令牌"}
        </button>
      </header>
      {error && !create && !revoke && <p className="error">{error}</p>}
      <div className="scroll">
        <table>
          <thead>
            <tr>
              {[
                "令牌名称",
                "授权应用",
                "令牌尾号",
                "创建时间",
                "最近使用",
                "状态",
                "操作",
              ].map((k) => (
                <th key={k}>{k}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {list.map((t) => (
              <tr key={t.ID}>
                <td>{t.Name}</td>
                <td className="scope">{scope(t)}</td>
                <td className="mono">•••• {t.Suffix}</td>
                <td>{t.Created}</td>
                <td>{t.Last || "从未使用"}</td>
                <td>
                  <i className={t.Revoked ? "grey" : "green"} />
                  {t.Revoked ? "已吊销" : "有效"}
                </td>
                <td>
                  {t.Revoked ? (
                    <small>{t.Revoked} 吊销</small>
                  ) : (
                    <button className="danger" onClick={() => setRevoke(t)}>
                      吊销
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <footer>
        <small>共 {list.length} 个令牌</small>
        <small>
          {mcp
            ? "可查询实例并读写授权范围内的配置"
            : "仅可查询、摘除和恢复授权应用的实例"}
        </small>
      </footer>
      {(create || revoke) && (
        <div className="overlay">
          <div className="modal" role="dialog">
            <header>
              <h1>
                {revoke
                  ? "吊销" + title + "？"
                  : secret
                    ? title + "已签发"
                    : (mcp ? "签发" : "新增") + title}
              </h1>
            </header>
            <form
              onSubmit={(e) => {
                e.preventDefault();
                if (!busy && !secret) void submit();
              }}
            >
              <fieldset className="fields" disabled={busy}>
                {revoke ? (
                  <>
                    <div className="summary">
                      {revoke.Name}　•••• {revoke.Suffix}
                      <br />
                      授权应用　{scope(revoke)}
                    </div>
                    <p className="warn">
                      吊销立即生效，无法撤销。
                      {mcp
                        ? "Agent 将无法查询实例或读写配置，已保存的配置保持不变。"
                        : "脚本将无法查询、摘除或恢复实例。已摘除的实例不会自动恢复。"}
                    </p>
                  </>
                ) : secret ? (
                  <>
                    <div className="summary">
                      {name} · {scope({ All: all, Apps: ids })}
                    </div>
                    <label>
                      完整令牌
                      <textarea
                        readOnly
                        value={secret}
                        onFocus={(e) => e.target.select()}
                      />
                    </label>
                    <button
                      type="button"
                      onClick={async () => {
                        try {
                          await navigator.clipboard.writeText(secret);
                          setCopy("已复制");
                        } catch {
                          setCopy("请选中令牌手动复制");
                        }
                      }}
                    >
                      {copy}
                    </button>
                    <p className="warn">
                      完整令牌仅显示一次，请在关闭前保存。
                      {mcp
                        ? " MCP 管理入口为 " + location.origin + "/mcp。"
                        : ""}
                    </p>
                  </>
                ) : (
                  <>
                    <label>
                      令牌名称
                      <input
                        required
                        maxLength={60}
                        autoFocus
                        value={name}
                        onChange={(e) => setName(e.target.value)}
                      />
                    </label>
                    {mcp ? (
                      <>
                        <div className="row">
                          <label className="check">
                            <input
                              type="radio"
                              name="scope"
                              checked={!all}
                              onChange={() => setAll(false)}
                            />
                            指定应用
                          </label>
                          <label className="check">
                            <input
                              type="radio"
                              name="scope"
                              checked={all}
                              onChange={() => setAll(true)}
                            />
                            全部应用
                          </label>
                        </div>
                        {all ? (
                          <p className="warn">
                            允许创建新应用，并管理当前及未来的全部应用。
                          </p>
                        ) : (
                          <div className="choices">
                            {apps.map((a) => (
                              <label className="check" key={a.ID}>
                                <input
                                  type="checkbox"
                                  checked={ids.includes(a.ID)}
                                  onChange={(e) =>
                                    setIds(
                                      e.target.checked
                                        ? [...ids, a.ID]
                                        : ids.filter((x) => x !== a.ID),
                                    )
                                  }
                                />
                                {a.Name}
                              </label>
                            ))}
                            {!apps.length && "暂无应用"}
                          </div>
                        )}
                        <div className="summary">
                          查询实例　地址、状态、节点进度及连接数
                          <br />
                          读写配置　应用、路由、上游地址和路径白名单
                        </div>
                        <small>
                          允许直接填写内网上游地址。不能管理令牌、摘除或恢复实例。
                        </small>
                      </>
                    ) : (
                      <>
                        <label>
                          授权应用
                          <select
                            value={all ? "*" : ids[0] || ""}
                            required
                            onChange={(e) => {
                              const id = e.target.value;
                              setAll(id === "*");
                              setIds(id && id !== "*" ? [id] : []);
                            }}
                          >
                            <option value="">请选择授权范围</option>
                            <option value="*">全部应用（含新增）</option>
                            {opts}
                          </select>
                        </label>
                        <div className="summary">
                          查询实例状态　·　摘除实例　·　恢复实例
                        </div>
                      </>
                    )}
                    <small>令牌只在签发后完整显示一次。</small>
                  </>
                )}
              </fieldset>
              <footer>
                {error && <span className="error">{error}</span>}
                <button type="button" disabled={busy} onClick={close}>
                  {secret ? "完成" : "取消"}
                </button>
                {!secret && (
                  <button
                    type="submit"
                    disabled={
                      busy ||
                      (!revoke && (!name.trim() || (!all && !ids.length)))
                    }
                    className={revoke ? "red" : "primary"}
                  >
                    {revoke ? "确认吊销" : mcp ? "确认签发" : "创建令牌"}
                  </button>
                )}
              </footer>
            </form>
          </div>
        </div>
      )}
    </section>
  );
}
