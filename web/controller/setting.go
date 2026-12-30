package controller

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/logger"
	"github.com/konstpic/sharx-code/v2/util/crypto"
	"github.com/konstpic/sharx-code/v2/web/entity"
	"github.com/konstpic/sharx-code/v2/web/rbac"
	"github.com/konstpic/sharx-code/v2/web/service"
	"github.com/konstpic/sharx-code/v2/web/session"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	"github.com/skip2/go-qrcode"
	"github.com/xlzd/gotp"
)

// updateUserForm represents the form for updating user credentials.
type updateUserForm struct {
	OldUsername string `json:"oldUsername" form:"oldUsername"`
	OldPassword string `json:"oldPassword" form:"oldPassword"`
	NewUsername string `json:"newUsername" form:"newUsername"`
	NewPassword string `json:"newPassword" form:"newPassword"`
}

type twoFactorCodeForm struct {
	Code string `json:"code" form:"code"`
}

type uiPreferenceGetForm struct {
	Key string `json:"key" form:"key"`
}

type uiPreferenceSetForm struct {
	Key   string `json:"key" form:"key"`
	Value string `json:"value" form:"value"`
}

// SettingController handles settings and user management operations.
type SettingController struct {
	settingService service.SettingService
	userService    service.UserService
	panelService   service.PanelService
	inboundService service.InboundService
	templateHub    service.TemplateHubService
	localTemplates service.LocalTemplateService
}

// NewSettingController creates a new SettingController and initializes its routes.
func NewSettingController(g *gin.RouterGroup) *SettingController {
	a := &SettingController{}
	a.initRouter(g)
	return a
}

// initRouter sets up the routes for settings management.
func (a *SettingController) initRouter(g *gin.RouterGroup) {
	g = g.Group("/setting")

	g.GET("/deploymentMode", func(c *gin.Context) {
		on, err := a.settingService.GetMultiNodeMode()
		jsonObj(c, gin.H{"multiNodeMode": on}, err)
	})
	g.POST("/all", a.getAllSetting)
	g.GET("/failover-probe", a.getFailoverProbe)
	g.GET("/history", a.settingHistory)
	g.GET("/history/:id", a.settingDetail)
	g.POST("/history/:id/restore", a.restoreSettings)
	g.POST("/failover-probe", a.updateFailoverProbe)
	g.POST("/defaultSettings", a.getDefaultSettings)
	g.POST("/update", a.updateSetting)
	g.POST("/updateUser", a.updateUser)
	g.POST("/restartPanel", a.restartPanel)
	g.GET("/getDefaultJsonConfig", a.getDefaultXrayConfig)
	g.GET("/grafana/dashboard", a.getGrafanaDashboard)

	g.POST("/subscriptionPageConfig/list", a.subscriptionPageConfigList)
	g.POST("/subscriptionPageConfig/get", a.subscriptionPageConfigGet)
	g.POST("/subscriptionPageConfig/save", a.subscriptionPageConfigSave)
	g.POST("/designerLibrary/get", a.designerLibraryGet)
	g.POST("/designerLibrary/save", a.designerLibrarySave)

	a.registerTemplateHubRoutes(g)
	g.POST("/sessions/list", a.listLoginSessions)
	g.POST("/sessions/revoke", a.revokeLoginSession)
	g.POST("/sessions/revokeOthers", a.revokeOtherLoginSessions)
	g.POST("/twoFactor/begin", a.beginTwoFactorSetup)
	g.POST("/twoFactor/complete", a.completeTwoFactorSetup)
	g.POST("/twoFactor/cancel", a.cancelTwoFactorSetup)
	g.POST("/twoFactor/disable", a.disableTwoFactor)
	g.POST("/recoveryCodes/generate", a.generateRecoveryCodes)
	g.GET("/recoveryCodes/status", a.recoveryCodesStatus)
	g.POST("/ui/get", a.getUIPreference)
	g.POST("/ui/set", a.setUIPreference)
	g.POST("/newYear2027", claimNewYear2027)
	g.POST("/generateSecretPaths", a.generateSecretPaths)
	g.POST("/saveSecretPaths", a.saveSecretPaths)
	g.GET("/secretPathsMeta", a.secretPathsMeta)

	// Initialize migration controller
	NewMigrationController(g)
}

// getAllSetting retrieves all current settings.
func (a *SettingController) getAllSetting(c *gin.Context) {
	if c.Query("withRevision") == "1" && can(c, rbac.SettingsRead) {
		value, version, e := a.settingService.FormWithRevision()
		c.Header("Cache-Control", "no-store")
		if e != nil {
			jsonMsg(c, "", errors.New("settings unavailable"))
			return
		}
		jsonObj(c, struct {
			*entity.AllSetting
			Revision int64 `json:"settingsRevision"`
		}{value, version}, nil)
		return
	}
	allSetting, err := a.settingService.GetAllSetting()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.getSettings"), err)
		return
	}
	if !can(c, rbac.SettingsRead) {
		redactSettings(allSetting) // the UI shell needs the non-secret part (multi-node mode, formats) for every user
	}
	jsonObj(c, allSetting, nil)
}

// redactSettings clears the secrets and infrastructure details of the settings for users without settings:read.
func redactSettings(s *entity.AllSetting) {
	s.TgBotToken, s.TgBotProxy, s.TgBotAPIServer, s.TgBotChatId = "", "", "", ""
	s.TwoFactorToken = ""
	s.GrafanaLokiUrl, s.GrafanaVictoriaMetricsUrl = "", ""
	s.WebCertFile, s.WebKeyFile, s.SubCertFile, s.SubKeyFile = "", "", "", ""
	s.ExternalTrafficInformURI = ""
}

// getDefaultSettings retrieves the default settings based on the host.
func (a *SettingController) getDefaultSettings(c *gin.Context) {
	result, err := a.settingService.GetDefaultSettings(c.Request.Host)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.getSettings"), err)
		return
	}
	jsonObj(c, result, nil)
}

type secretPathsBody struct {
	Target      string `json:"target"`
	WebBasePath string `json:"webBasePath"`
	SubPath     string `json:"subPath"`
}

func (a *SettingController) secretPathsMeta(c *gin.Context) {
	jsonObj(c, a.settingService.PanelEnvMeta(), nil)
}

// generateSecretPaths assigns a random panel or subscription URL prefix.
func (a *SettingController) generateSecretPaths(c *gin.Context) {
	var body secretPathsBody
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.secretPathsGenerateError"), err)
		return
	}
	switch body.Target {
	case "web":
		if _, err := a.settingService.WithActor(actorOf(c)).GenerateWebPathOnly(); err != nil {
			jsonMsg(c, I18nWeb(c, "pages.settings.secretPathsGenerateError"), err)
			return
		}
	case "sub":
		if _, err := a.settingService.WithActor(actorOf(c)).GenerateSubPathOnly(); err != nil {
			jsonMsg(c, I18nWeb(c, "pages.settings.secretPathsGenerateError"), err)
			return
		}
	default:
		jsonMsg(c, I18nWeb(c, "pages.settings.secretPathsGenerateError"), fmt.Errorf("target must be web or sub"))
		return
	}
	webPath, _ := a.settingService.GetBasePath()
	subPath, _ := a.settingService.GetSubPath()
	jsonObj(c, gin.H{
		"webBasePath":     webPath,
		"subPath":         subPath,
		"requiresRestart": true,
		"target":          body.Target,
	}, nil)
}

func (a *SettingController) saveSecretPaths(c *gin.Context) {
	var body secretPathsBody
	if err := c.ShouldBindJSON(&body); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.secretPathsSaveError"), err)
		return
	}
	if strings.TrimSpace(body.WebBasePath) == "" {
		jsonMsg(c, I18nWeb(c, "pages.settings.secretPathsSaveError"), fmt.Errorf("webBasePath is required"))
		return
	}
	webPath, subPath, err := a.settingService.WithActor(actorOf(c)).SaveSecretPaths(body.WebBasePath, body.SubPath)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.secretPathsSaveError"), err)
		return
	}
	jsonObj(c, gin.H{
		"webBasePath":     webPath,
		"subPath":         subPath,
		"requiresRestart": true,
	}, nil)
}

// updateSetting updates all settings with the provided data.
func (a *SettingController) updateSetting(c *gin.Context) {
	allSetting := &entity.AllSetting{}
	err := c.ShouldBind(allSetting)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), err)
		return
	}
	// Compare with the locked row set so a concurrent administrator's security
	// changes cannot be overwritten by a stale ordinary settings form.
	denied := false
	var expected *int64
	if value, ok := c.GetQuery("expectedRevision"); ok {
		v, e := strconv.ParseInt(value, 10, 64)
		if e != nil || v < 0 {
			jsonMsg(c, "", errors.New("invalid settings revision"))
			return
		}
		expected = &v
	}
	err = a.settingService.WithActor(actorOf(c)).UpdateCheckedSettings(allSetting, expected, func(cur *entity.AllSetting) error {
		if !can(c, rbac.SettingsSecurity) && securitySettingsDiffer(cur, allSetting) {
			denied = true
			return fmt.Errorf("security settings changed")
		}
		return nil
	})
	if denied {
		forbid(c, "Forbidden: missing permission "+rbac.SettingsSecurity+" (security settings were changed)")
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), err)
}

// securityFieldPrefixes name the settings fields that belong to settings:security.
var securityFieldPrefixes = []string{"Web", "SessionMaxAge", "TgBot", "TwoFactor", "TgTwoFactor", "SubCertFile", "SubKeyFile", "Grafana", "ExternalTraffic"}

// securitySettingsDiffer reports whether any security-related setting differs between the stored and the submitted values.
func securitySettingsDiffer(cur, next *entity.AllSetting) bool {
	a, b := reflect.ValueOf(cur).Elem(), reflect.ValueOf(next).Elem()
	t := a.Type()
	for i := 0; i < t.NumField(); i++ {
		name := t.Field(i).Name
		for _, pre := range securityFieldPrefixes {
			if strings.HasPrefix(name, pre) {
				if !reflect.DeepEqual(a.Field(i).Interface(), b.Field(i).Interface()) {
					return true
				}
				break
			}
		}
	}
	return false
}

// updateUser updates the current user's username and password.
func (a *SettingController) updateUser(c *gin.Context) {
	form := &updateUserForm{}
	err := c.ShouldBind(form)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), err)
		return
	}
	user := session.GetLoginUser(c)
	if user.Username != form.OldUsername || !crypto.CheckPasswordHash(user.Password, form.OldPassword) {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifyUserError"), errors.New(I18nWeb(c, "pages.settings.toasts.originalUserPassIncorrect")))
		return
	}
	if form.NewUsername == "" || form.NewPassword == "" {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifyUserError"), errors.New(I18nWeb(c, "pages.settings.toasts.userPassMustBeNotEmpty")))
		return
	}
	err = a.userService.UpdateUser(user.Id, form.NewUsername, form.NewPassword)
	if err == nil {
		user.Username = form.NewUsername
		user.Password, _ = crypto.HashPasswordAsBcrypt(form.NewPassword)
		session.SetLoginUser(c, user)
		tgbot := service.Tgbot{}
		if tgbot.IsRunning() {
			detail := fmt.Sprintf("<b>User:</b> %s → %s\n", form.OldUsername, form.NewUsername)
			tgbot.NotifyPanelAction("Panel admin login changed", detail, getRemoteIp(c))
		}
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifyUser"), err)
}

// restartPanel performs a full process restart (not just an in-process SIGHUP reload).
// In Docker it sends SIGTERM to PID 1 so the container supervisor restarts the binary.
// On bare-metal (systemd Restart=always / supervisor) os.Exit(0) is used as fallback.
func (a *SettingController) restartPanel(c *gin.Context) {
	err := a.panelService.RestartContainer(time.Second * 3)
	if err == nil {
		tgbot := service.Tgbot{}
		if tgbot.IsRunning() {
			tgbot.NotifyPanelAction("Panel process restart requested", "The service will exit and come back in a few seconds.\n", getRemoteIp(c))
		}
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.restartPanelSuccess"), err)
}

// getDefaultXrayConfig retrieves the default Xray configuration.
func (a *SettingController) getDefaultXrayConfig(c *gin.Context) {
	defaultJsonConfig, err := a.settingService.GetDefaultXrayConfig()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.getSettings"), err)
		return
	}
	jsonObj(c, defaultJsonConfig, nil)
}

// getGrafanaDashboard returns the Grafana dashboard JSON file for download.
func (a *SettingController) getGrafanaDashboard(c *gin.Context) {
	dashboardJSON, err := a.settingService.GetGrafanaDashboard()
	if err != nil {
		jsonMsg(c, "Failed to load Grafana dashboard", err)
		return
	}
	c.Header("Content-Type", "application/json")
	c.Header("Content-Disposition", "attachment; filename=sharx-grafana-dashboard.json")
	c.String(http.StatusOK, dashboardJSON)
}

func (a *SettingController) beginTwoFactorSetup(c *gin.Context) {
	user := session.GetLoginUser(c)
	if user == nil {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.security.twoFactorBeginUnauthorized"))
		return
	}
	secret := gotp.RandomSecret(20)
	if secret == "" {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.security.twoFactorBeginError"))
		return
	}
	session.SetPendingTwoFactorSecret(c, secret)
	if err := sessions.Default(c).Save(); err != nil {
		logger.Warning("2FA begin session save:", err)
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.security.twoFactorBeginError"))
		return
	}
	totp := gotp.NewDefaultTOTP(secret)
	uri := totp.ProvisioningUri(user.Username, "SharX Panel")
	png, err := qrcode.Encode(uri, qrcode.Medium, 256)
	if err != nil {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.security.twoFactorBeginError"))
		return
	}
	jsonObj(c, map[string]any{
		"secret":          secret,
		"provisioningUri": uri,
		"qrPngBase64":     base64.StdEncoding.EncodeToString(png),
	}, nil)
}

func (a *SettingController) completeTwoFactorSetup(c *gin.Context) {
	form := &twoFactorCodeForm{}
	if err := c.ShouldBind(form); err != nil {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.security.twoFactorCompleteError"))
		return
	}
	secret := session.GetPendingTwoFactorSecret(c)
	if secret == "" {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.security.twoFactorCompleteError"))
		return
	}
	if !service.VerifyTOTPCode(secret, form.Code) {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.security.twoFactorModalError"))
		return
	}
	user := session.GetLoginUser(c)
	if user == nil {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.security.twoFactorBeginUnauthorized"))
		return
	}
	if err := service.EnableUserTwoFactor(user.Id, secret); err != nil {
		logger.Warning("EnableUserTwoFactor:", err)
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.security.twoFactorCompleteError"))
		return
	}
	service.Audit.Record(service.Actor{Principal: currentPrincipal(c), IP: getRemoteIp(c)}, "user.two_factor_enable", "user", fmt.Sprint(user.Id), user.Username, nil, nil, "ok", "")
	session.ClearPendingTwoFactorSecret(c)
	if err := sessions.Default(c).Save(); err != nil {
		logger.Warning("session save after 2FA setup:", err)
	}
	// the codes that replace the authenticator if the phone is lost: shown once, now
	codes, _ := service.GenerateRecoveryCodes(user.Id)
	service.InvalidateRBAC()
	jsonMsgObj(c, I18nWeb(c, "pages.settings.security.twoFactorModalSetSuccess"), gin.H{"recoveryCodes": codes}, nil)
}

// generateRecoveryCodes replaces the user's recovery codes. The current authenticator code is required, so a stolen session
// alone cannot mint codes that would work after the session ends.
func (a *SettingController) generateRecoveryCodes(c *gin.Context) {
	user := session.GetLoginUser(c)
	if user == nil {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.security.twoFactorBeginUnauthorized"))
		return
	}
	form := &twoFactorCodeForm{}
	if err := c.ShouldBind(form); err != nil {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.security.twoFactorModalError"))
		return
	}
	enabled, secret := service.UserTwoFactor(user.Id)
	if !enabled || !service.VerifyTOTPCode(secret, strings.TrimSpace(form.Code)) {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.security.twoFactorModalError"))
		return
	}
	codes, err := service.GenerateRecoveryCodes(user.Id)
	if err != nil {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.toasts.modifySettings"))
		return
	}
	service.Audit.Record(service.Actor{Principal: currentPrincipal(c), IP: getRemoteIp(c)}, "user.recovery_codes", "user", fmt.Sprint(user.Id), user.Username, nil, nil, "ok", "new set generated")
	jsonObj(c, gin.H{"recoveryCodes": codes}, nil)
}

func (a *SettingController) recoveryCodesStatus(c *gin.Context) {
	user := session.GetLoginUser(c)
	if user == nil {
		pureJsonMsg(c, http.StatusOK, false, "")
		return
	}
	enabled, _ := service.UserTwoFactor(user.Id)
	jsonObj(c, gin.H{"totp": enabled, "remaining": service.RemainingRecoveryCodes(user.Id)}, nil)
}

// disableTwoFactor turns off the caller's own 2FA. The current code is required, so a stolen session alone cannot do it.
func (a *SettingController) disableTwoFactor(c *gin.Context) {
	user := session.GetLoginUser(c)
	if user == nil {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.security.twoFactorBeginUnauthorized"))
		return
	}
	form := &twoFactorCodeForm{}
	if err := c.ShouldBind(form); err != nil {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.security.twoFactorModalError"))
		return
	}
	enabled, secret := service.UserTwoFactor(user.Id)
	if !enabled {
		jsonMsg(c, "", nil)
		return
	}
	if !service.VerifyTOTPCode(secret, form.Code) {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.security.twoFactorModalError"))
		return
	}
	if err := service.DisableUserTwoFactor(user.Id); err != nil {
		logger.Warning("DisableUserTwoFactor:", err)
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "pages.settings.toasts.modifySettings"))
		return
	}
	service.Audit.Record(service.Actor{Principal: currentPrincipal(c), IP: getRemoteIp(c)}, "user.two_factor_disable", "user", fmt.Sprint(user.Id), user.Username, nil, nil, "ok", "")
	jsonMsg(c, I18nWeb(c, "pages.settings.security.twoFactorModalDeleteSuccess"), nil)
}

func (a *SettingController) cancelTwoFactorSetup(c *gin.Context) {
	session.ClearPendingTwoFactorSecret(c)
	if err := sessions.Default(c).Save(); err != nil {
		logger.Warning("session save after 2FA cancel:", err)
	}
	jsonMsg(c, "", nil)
}

func (a *SettingController) getUIPreference(c *gin.Context) {
	form := &uiPreferenceGetForm{}
	if err := c.ShouldBind(form); err != nil {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "fail"))
		return
	}
	userId := 0
	if user := session.GetLoginUser(c); user != nil {
		userId = user.Id
	}
	v, err := a.settingService.GetUIPreferenceForUser(userId, form.Key)
	if err != nil {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "fail"))
		return
	}
	jsonObj(c, map[string]string{"key": form.Key, "value": v}, nil)
}

func (a *SettingController) setUIPreference(c *gin.Context) {
	form := &uiPreferenceSetForm{}
	if err := c.ShouldBind(form); err != nil {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "fail"))
		return
	}
	// Unlike dashboardView, panelTheme changes every account and the login
	// page. The exemptions for personal preferences do not apply to this key.
	if form.Key == "panelTheme" {
		p := currentPrincipal(c)
		if !p.Can(rbac.SettingsUpdate) {
			forbid(c, "Forbidden: missing permission "+rbac.SettingsUpdate)
			return
		}
		if !scopeAllows(c, p, http.MethodPost, "/panel/setting/update") {
			return
		}
		if p.MFARequired && !p.MFAEnrolled && !session.MFAExempt(c) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "code": "mfa_enrollment_required", "msg": "Set up a second factor to continue"})
			return
		}
	}
	userId := 0
	if user := session.GetLoginUser(c); user != nil {
		userId = user.Id
	}
	err := a.settingService.SetUIPreferenceForUser(userId, form.Key, form.Value)
	if err != nil {
		pureJsonMsg(c, http.StatusOK, false, I18nWeb(c, "fail"))
		return
	}
	jsonMsg(c, "", nil)
}

type revokeSessionForm struct {
	ID string `json:"id" form:"id"`
}

// listLoginSessions returns the active panel login sessions of the current admin.
func (a *SettingController) listLoginSessions(c *gin.Context) {
	user := session.GetLoginUser(c)
	if user == nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	rows, err := session.ListLoginSessions(c, user.Id)
	if err != nil {
		jsonMsg(c, "Failed to list sessions", err)
		return
	}
	jsonObj(c, rows, nil)
}

// revokeLoginSession ends one active session of the current admin (not the one making the request).
func (a *SettingController) revokeLoginSession(c *gin.Context) {
	user := session.GetLoginUser(c)
	if user == nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	form := &revokeSessionForm{}
	if err := c.ShouldBind(form); err != nil || form.ID == "" {
		jsonMsg(c, "Failed to end session", errors.New("session id is required"))
		return
	}
	if form.ID == session.CurrentSessionID(c) {
		jsonMsg(c, "Failed to end session", errors.New("use logout to end the current session"))
		return
	}
	if !session.RevokeLoginSession(user.Id, form.ID) {
		jsonMsg(c, "Failed to end session", errors.New("session not found"))
		return
	}
	if tgbot := (service.Tgbot{}); tgbot.IsRunning() {
		tgbot.NotifyPanelAction("Panel session ended", "", getRemoteIp(c))
	}
	jsonMsg(c, "Session ended", nil)
}

// revokeOtherLoginSessions ends all sessions of the current admin except the current one.
func (a *SettingController) revokeOtherLoginSessions(c *gin.Context) {
	user := session.GetLoginUser(c)
	if user == nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	n := session.RevokeOtherLoginSessions(user.Id, session.CurrentSessionID(c))
	if tgbot := (service.Tgbot{}); tgbot.IsRunning() && n > 0 {
		tgbot.NotifyPanelAction("Other panel sessions ended", fmt.Sprintf("<b>Count:</b> %d\n", n), getRemoteIp(c))
	}
	jsonObj(c, n, nil)
}
