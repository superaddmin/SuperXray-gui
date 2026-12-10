package sub

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/logger"
	"github.com/superaddmin/SuperXray-gui/v2/web/service"
	"gorm.io/gorm"
)

type subRuntimeSnapshot struct {
	subTitle             string
	subSupportUrl        string
	subProfileUrl        string
	subAnnounce          string
	subEnableRouting     bool
	subRoutingRules      string
	updateInterval       string
	subClashFullTemplate bool
	aiPolicy             ClashAIPolicyOptions
	xrayTemplateJSON     string
}

// SUBController handles HTTP requests for subscription links and JSON configurations.
type SUBController struct {
	subTitle         string
	subSupportUrl    string
	subProfileUrl    string
	subAnnounce      string
	subEnableRouting bool
	subRoutingRules  string
	subPath          string
	subJsonPath      string
	subClashPath     string
	jsonEnabled      bool
	clashEnabled     bool
	subEncrypt       bool
	updateInterval   string

	subService      *SubService
	subJsonService  *SubJsonService
	subClashService *SubClashService
	settingService  *service.SettingService

	cacheMu        sync.RWMutex
	cachedDB       *gorm.DB
	cachedRev      uint64
	cachedSnapshot *subRuntimeSnapshot
}

// NewSUBController creates a new subscription controller with the given configuration.
func NewSUBController(
	g *gin.RouterGroup,
	subPath string,
	jsonPath string,
	clashPath string,
	jsonEnabled bool,
	clashEnabled bool,
	encrypt bool,
	showInfo bool,
	rModel string,
	update string,
	jsonFragment string,
	jsonNoise string,
	jsonMux string,
	jsonRules string,
	subTitle string,
	subSupportUrl string,
	subProfileUrl string,
	subAnnounce string,
	subEnableRouting bool,
	subRoutingRules string,
	subClashFullTemplate bool,
) *SUBController {
	sub := NewSubService(showInfo, rModel)
	a := &SUBController{
		subTitle:         subTitle,
		subSupportUrl:    subSupportUrl,
		subProfileUrl:    subProfileUrl,
		subAnnounce:      subAnnounce,
		subEnableRouting: subEnableRouting,
		subRoutingRules:  subRoutingRules,
		subPath:          subPath,
		subJsonPath:      jsonPath,
		subClashPath:     clashPath,
		jsonEnabled:      jsonEnabled,
		clashEnabled:     clashEnabled,
		subEncrypt:       encrypt,
		updateInterval:   update,

		subService:      sub,
		subJsonService:  NewSubJsonService(jsonFragment, jsonNoise, jsonMux, jsonRules, sub),
		subClashService: NewSubClashService(sub).WithRoutingSettings(subEnableRouting, subRoutingRules).WithFullTemplate(subClashFullTemplate),
	}
	a.initRouter(g)
	return a
}

// WithSettingService attaches a live SettingService so subscription handlers
// pick up configuration and Xray template updates without restarting the panel.
func (a *SUBController) WithSettingService(settingService *service.SettingService) *SUBController {
	a.settingService = settingService
	return a
}

func (a *SUBController) runtimeSnapshot(c *gin.Context) *subRuntimeSnapshot {
	if a.settingService == nil {
		return &subRuntimeSnapshot{
			subTitle: a.subTitle, subSupportUrl: a.subSupportUrl, subProfileUrl: a.subProfileUrl,
			subAnnounce: a.subAnnounce, subEnableRouting: a.subEnableRouting,
			subRoutingRules: a.subRoutingRules, updateInterval: a.updateInterval,
		}
	}

	// A database restore swaps the handle under the request's database lease.
	// A snapshot from the old database must never be served after that swap.
	db := database.GetDB()
	a.cacheMu.RLock()
	if a.cachedSnapshot != nil && a.cachedDB == db && a.cachedRev == service.SettingsRevision() {
		snap := a.cachedSnapshot
		a.cacheMu.RUnlock()
		return snap
	}
	a.cacheMu.RUnlock()

	a.cacheMu.Lock()
	defer a.cacheMu.Unlock()
	if a.cachedDB != db {
		a.cachedDB = db
		a.cachedSnapshot = nil
	}
	rev := service.SettingsRevision()
	if a.cachedSnapshot != nil && a.cachedRev == rev {
		return a.cachedSnapshot
	}

	var snap subRuntimeSnapshot
	policy := &snap.aiPolicy
	err := a.settingService.ReadSettings(map[string]*string{
		"subTitle":                 &snap.subTitle,
		"subSupportUrl":            &snap.subSupportUrl,
		"subProfileUrl":            &snap.subProfileUrl,
		"subAnnounce":              &snap.subAnnounce,
		"subRoutingRules":          &snap.subRoutingRules,
		"subUpdates":               &snap.updateInterval,
		"subClashAiPolicyMode":     &policy.Mode,
		"subClashAiGroupType":      &policy.GroupType,
		"subClashAiExtraRules":     &policy.ExtraRules,
		"subClashRuleProviderBase": &policy.RuleProviderBase,
		"xrayOutboundTestUrl":      &policy.FallbackTestURL,
		"xrayTemplateConfig":       &snap.xrayTemplateJSON,
	}, map[string]*bool{
		"subEnableRouting":           &snap.subEnableRouting,
		"subClashFullTemplateEnable": &snap.subClashFullTemplate,
		"subClashAiResidentialOnly":  &policy.ResidentialOnly,
		"subClashAiBlockQuic":        &policy.BlockQuic,
		"subClashDnsFollowAiGroup":   &policy.DnsFollowAiGroup,
	})
	if err != nil {
		// Keep the old revision so the next request retries a failed refresh.
		if a.cachedSnapshot == nil {
			c.Status(503)
		}
		return a.cachedSnapshot
	}
	snap.aiPolicy = normalizeClashAIPolicyOptions(snap.aiPolicy)
	a.cachedRev = rev
	a.cachedSnapshot = &snap
	return &snap
}

func (a *SUBController) clashServiceForSnapshot(snap *subRuntimeSnapshot) *SubClashService {
	if a.settingService == nil {
		return a.subClashService
	}
	return NewSubClashService(a.subService).
		WithRoutingSettings(snap.subEnableRouting, snap.subRoutingRules).
		WithFullTemplate(snap.subClashFullTemplate).
		WithAIPolicy(snap.aiPolicy).
		WithXrayTemplateJSON(snap.xrayTemplateJSON)
}

// initRouter registers HTTP routes for subscription links and JSON endpoints
// on the provided router group.
func (a *SUBController) initRouter(g *gin.RouterGroup) {
	// Apply before handlers so errors and diagnostics cannot be cached either.
	g = g.Group("", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Next()
	})
	gLink := g.Group(a.subPath)
	gLink.GET(":subid", a.subs)
	gLink.GET(":subid/diagnose", a.diagnoseSubs)
	if a.jsonEnabled {
		gJson := g.Group(a.subJsonPath)
		gJson.GET(":subid", a.subJsons)
		gJson.GET(":subid/diagnose", a.diagnoseJSONSubs)
	}
	if a.clashEnabled {
		gClash := g.Group(a.subClashPath)
		gClash.GET(":subid", a.subClashs)
		gClash.GET(":subid/diagnose", a.diagnoseClashSubs)
	}
}

// subs handles HTTP requests for subscription links, returning subscription data.
func (a *SUBController) subs(c *gin.Context) {
	subId := c.Param("subid")
	scheme, host, hostWithPort, _ := a.subService.ResolveRequest(c)
	profile := subscriptionTargetProfile(c.Query("target"))
	switch resolveTargetSubscriptionFormat(profile, a.jsonEnabled, a.clashEnabled) {
	case subscriptionFormatJSON:
		a.renderJSONSubscription(c, subId, scheme, host, hostWithPort)
		return
	case subscriptionFormatClash:
		a.renderClashSubscription(c, subId, scheme, host, hostWithPort)
		return
	}
	subs, _, traffic, err := a.subService.GetSubs(subId, host)
	if err != nil || len(subs) == 0 {
		c.String(400, "Error!")
	} else {
		result := ""
		for _, sub := range subs {
			result += sub + "\n"
		}

		// Add headers
		snap := a.runtimeSnapshot(c)
		if snap == nil {
			return
		}
		header := fmt.Sprintf("upload=%d; download=%d; total=%d; expire=%d", traffic.Up, traffic.Down, traffic.Total, traffic.ExpiryTime/1000)
		profileUrl := snap.subProfileUrl
		if profileUrl == "" {
			profileUrl = fmt.Sprintf("%s://%s%s", scheme, hostWithPort, c.Request.RequestURI)
		}
		a.ApplyCommonHeaders(c, header, snap.updateInterval, snap.subTitle, snap.subSupportUrl, profileUrl, snap.subAnnounce, snap.subEnableRouting, snap.subRoutingRules)

		if a.subEncrypt {
			c.String(200, base64.StdEncoding.EncodeToString([]byte(result)))
		} else {
			c.String(200, result)
		}
	}
}

// subJsons 处理 JSON 订阅请求并复用统一的 JSON 订阅渲染逻辑。
func (a *SUBController) subJsons(c *gin.Context) {
	subId := c.Param("subid")
	scheme, host, hostWithPort, _ := a.subService.ResolveRequest(c)
	a.renderJSONSubscription(c, subId, scheme, host, hostWithPort)
}

// renderJSONSubscription 生成 Xray JSON 订阅并写入通用订阅响应头。
func (a *SUBController) renderJSONSubscription(c *gin.Context, subId string, scheme string, host string, hostWithPort string) {
	jsonSub, header, err := a.subJsonService.GetJson(subId, host)
	if err != nil || len(jsonSub) == 0 {
		c.String(400, "Error!")
	} else {
		snap := a.runtimeSnapshot(c)
		if snap == nil {
			return
		}
		profileUrl := snap.subProfileUrl
		if profileUrl == "" {
			profileUrl = fmt.Sprintf("%s://%s%s", scheme, hostWithPort, c.Request.RequestURI)
		}
		a.ApplyCommonHeaders(c, header, snap.updateInterval, snap.subTitle, snap.subSupportUrl, profileUrl, snap.subAnnounce, snap.subEnableRouting, snap.subRoutingRules)

		c.String(200, jsonSub)
	}
}

// subClashs 处理 Clash/Mihomo 订阅请求并复用统一的 YAML 渲染逻辑。
func (a *SUBController) subClashs(c *gin.Context) {
	subId := c.Param("subid")
	scheme, host, hostWithPort, _ := a.subService.ResolveRequest(c)
	a.renderClashSubscription(c, subId, scheme, host, hostWithPort)
}

// renderClashSubscription 生成 Clash/Mihomo YAML 订阅并写入通用订阅响应头。
func (a *SUBController) renderClashSubscription(c *gin.Context, subId string, scheme string, host string, hostWithPort string) {
	snap := a.runtimeSnapshot(c)
	if snap == nil {
		return
	}
	clashSvc := a.clashServiceForSnapshot(snap)
	clashSub, header, err := clashSvc.GetClash(subId, host)
	if err != nil || len(clashSub) == 0 {
		c.String(400, "Error!")
	} else {
		profileUrl := snap.subProfileUrl
		if profileUrl == "" {
			profileUrl = fmt.Sprintf("%s://%s%s", scheme, hostWithPort, c.Request.RequestURI)
		}
		a.ApplyCommonHeaders(c, header, snap.updateInterval, snap.subTitle, snap.subSupportUrl, profileUrl, snap.subAnnounce, snap.subEnableRouting, snap.subRoutingRules)
		c.Data(200, "application/yaml; charset=utf-8", []byte(clashSub))
	}
}

// diagnoseSubs 根据目标客户端参数返回 URI 订阅入口的诊断统计。
func (a *SUBController) diagnoseSubs(c *gin.Context) {
	subId := c.Param("subid")
	profile := subscriptionTargetProfile(c.Query("target"))
	format := resolveTargetSubscriptionFormat(profile, a.jsonEnabled, a.clashEnabled)
	a.renderSubscriptionDiagnostic(c, subId, profile.Name, format)
}

// diagnoseJSONSubs 返回 Xray JSON 订阅入口的诊断统计。
func (a *SUBController) diagnoseJSONSubs(c *gin.Context) {
	subId := c.Param("subid")
	a.renderSubscriptionDiagnostic(c, subId, "xray", subscriptionFormatJSON)
}

// diagnoseClashSubs 返回 Clash/Mihomo 订阅入口的诊断统计。
func (a *SUBController) diagnoseClashSubs(c *gin.Context) {
	subId := c.Param("subid")
	a.renderSubscriptionDiagnostic(c, subId, "mihomo", subscriptionFormatClash)
}

// renderSubscriptionDiagnostic 查询订阅入站并输出安全精简的诊断 JSON。
func (a *SUBController) renderSubscriptionDiagnostic(c *gin.Context, subId string, target string, format subscriptionFormat) {
	inbounds, err := a.subService.getInboundsBySubId(subId)
	if err != nil {
		logger.Warning("diagnose subscription failed:", err)
		c.JSON(500, gin.H{"error": "failed to diagnose subscription"})
		return
	}
	var diagnostic SubscriptionDiagnostic
	_, host, _, _ := a.subService.ResolveRequest(c)
	switch format {
	case subscriptionFormatClash:
		snap := a.runtimeSnapshot(c)
		if snap == nil {
			return
		}
		clashSvc := a.clashServiceForSnapshot(snap)
		pendingRestart := a.settingService != nil && service.IsXrayTemplateRestartPending()
		diagnostic = diagnoseClashSubscription(inbounds, subId, host, clashSvc, pendingRestart)
	case subscriptionFormatJSON:
		counts := countProtocolNodes(inbounds, func(inbound *model.Inbound) int {
			configs, _ := a.subJsonService.buildJSONConfigs([]*model.Inbound{inbound}, subId, host)
			return len(configs)
		})
		diagnostic = diagnoseSubscriptionInbounds(inbounds, subId, format, counts)
	default:
		renderer := a.subService.linkRenderer(host)
		counts := countProtocolNodes(inbounds, func(inbound *model.Inbound) int {
			return renderer.linkNodeCount(inbound, subId)
		})
		diagnostic = diagnoseSubscriptionInbounds(inbounds, subId, format, counts)
	}
	// URI and JSON delivery require response-header settings once output exists.
	if format != subscriptionFormatClash && diagnostic.OutputNodes > 0 && a.runtimeSnapshot(c) == nil {
		return
	}
	diagnostic.Target = target
	c.JSON(200, diagnostic)
}

// ApplyCommonHeaders sets common HTTP headers for subscription responses including user info, update interval, and profile title.
func (a *SUBController) ApplyCommonHeaders(
	c *gin.Context,
	header,
	updateInterval,
	profileTitle string,
	profileSupportUrl string,
	profileUrl string,
	profileAnnounce string,
	profileEnableRouting bool,
	profileRoutingRules string,
) {
	c.Writer.Header().Set("Subscription-Userinfo", header)
	c.Writer.Header().Set("Profile-Update-Interval", updateInterval)

	// Basics
	if profileTitle != "" {
		c.Writer.Header().Set("Profile-Title", "base64:"+base64.StdEncoding.EncodeToString([]byte(profileTitle)))
	}
	if profileSupportUrl != "" {
		c.Writer.Header().Set("Support-Url", profileSupportUrl)
	}
	if profileUrl != "" {
		c.Writer.Header().Set("Profile-Web-Page-Url", profileUrl)
	}
	if profileAnnounce != "" {
		c.Writer.Header().Set("Announce", "base64:"+base64.StdEncoding.EncodeToString([]byte(profileAnnounce)))
	}

	// Advanced (Happ)
	c.Writer.Header().Set("Routing-Enable", strconv.FormatBool(profileEnableRouting))
	if profileRoutingRules != "" {
		c.Writer.Header().Set("Routing", profileRoutingRules)
	}
}
