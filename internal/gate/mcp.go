package gate

import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
)

type grantKey struct{}
type appQuery struct {
	Code string `json:"code"`
}
type instanceInfo struct {
	Code, URL string
	Status
}

func (s *Service) mcpHandler() http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "qiuxs-gate", Version: "1"}, nil)
	lookup := func(ctx context.Context, code string) (App, Snapshot, error) {
		x, err := s.Snapshot(ctx)
		if err != nil {
			return App{}, Snapshot{}, err
		}
		g := ctx.Value(grantKey{}).(Grant)
		for _, a := range x.Apps {
			if a.Code == code && g.allows(a.ID) {
				return a, x, nil
			}
		}
		return App{}, Snapshot{}, errNotFound
	}
	mcp.AddTool(server, &mcp.Tool{Name: "list_applications", Description: "列出授权范围内的应用编码与名称"}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		x, err := s.Snapshot(ctx)
		if err != nil {
			return nil, nil, err
		}
		apps := map[string]string{}
		g := ctx.Value(grantKey{}).(Grant)
		for _, a := range x.Apps {
			if g.allows(a.ID) {
				apps[a.Code] = a.Name
			}
		}
		return nil, apps, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "get_application", Description: "按编码读取应用完整配置和版本"}, func(ctx context.Context, _ *mcp.CallToolRequest, q appQuery) (*mcp.CallToolResult, any, error) {
		a, _, err := lookup(ctx, q.Code)
		return nil, a, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "query_instances", Description: "查询应用实例地址、调度状态、摘除确认和连接统计"}, func(ctx context.Context, _ *mcp.CallToolRequest, q appQuery) (*mcp.CallToolResult, any, error) {
		a, x, err := lookup(ctx, q.Code)
		if err != nil {
			return nil, nil, err
		}
		out := []instanceInfo{}
		for _, u := range a.Upstreams {
			out = append(out, instanceInfo{u.Code, u.URL, x.Status[u.ID]})
		}
		return nil, map[string]any{"instances": out}, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "save_application", Description: "提交完整应用配置。更新时先读取并保留 ID、Revision 和实例 ID。省略 TrafficRules 保留原监控规则，空数组清空。新规则 ID 留空，已有规则保留 ID，修改路径或匹配方式后由服务端重分配 ID。全部应用授权可新建，ID 留空，版本为 0。不得覆盖调度状态。"}, func(ctx context.Context, _ *mcp.CallToolRequest, a App) (*mcp.CallToolResult, any, error) {
		result, err := s.Save(ctx, a, ctx.Value(grantKey{}).(Grant))
		return nil, result, err
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g, err := s.authorize(r, "mcp")
		if err != nil {
			deny(w)
			return
		}
		handler.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), grantKey{}, g)))
	})
}
