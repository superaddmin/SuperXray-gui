// Package model defines the database models and data structures used by the SuperXray panel.
package model

import (
	"encoding/json"
	"fmt"

	"github.com/superaddmin/SuperXray-gui/v2/util/json_util"
	"github.com/superaddmin/SuperXray-gui/v2/util/xraycompat"
	"github.com/superaddmin/SuperXray-gui/v2/xray"
)

// Protocol represents the protocol type for Xray inbounds.
type Protocol string

// Protocol constants for different Xray inbound protocols
const (
	VMESS       Protocol = "vmess"
	VLESS       Protocol = "vless"
	Tunnel      Protocol = "tunnel"
	HTTP        Protocol = "http"
	Trojan      Protocol = "trojan"
	Shadowsocks Protocol = "shadowsocks"
	Mixed       Protocol = "mixed"
	WireGuard   Protocol = "wireguard"
	Tun         Protocol = "tun"
	// UI stores Hysteria v1 and v2 both as "hysteria" and uses
	// settings.version to discriminate. Imports from outside the panel
	// can carry the literal "hysteria2" string, so IsHysteria below
	// accepts both.
	Hysteria  Protocol = "hysteria"
	Hysteria2 Protocol = "hysteria2"
)

// IsHysteria returns true for both "hysteria" and "hysteria2".
// Use instead of a bare ==model.Hysteria check: a v2 inbound stored
// with the literal v2 string would otherwise fall through (#4081).
func IsHysteria(p Protocol) bool {
	return p == Hysteria || p == Hysteria2
}

// XrayProtocol returns the protocol name accepted by xray-core.
// Hysteria2 is a panel/client-facing alias; xray-core still expects
// "hysteria" in runtime and Xray JSON subscription configs.
func (p Protocol) XrayProtocol() Protocol {
	if p == Hysteria2 {
		return Hysteria
	}
	return p
}

// User represents a user account in the SuperXray panel.
type User struct {
	Id       int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// Inbound represents an Xray inbound configuration with traffic statistics and settings.
type Inbound struct {
	Revision             string               `json:"revision,omitempty" form:"revision" gorm:"-"`                                                                                                                  // Optimistic configuration fingerprint, independent of counters.
	Id                   int                  `json:"id" form:"id" gorm:"primaryKey;autoIncrement" example:"1"`                                                                                                     // Unique identifier
	UserId               int                  `json:"-"`                                                                                                                                                            // Associated user ID
	Up                   int64                `json:"up" form:"up"`                                                                                                                                                 // Upload traffic in bytes
	Down                 int64                `json:"down" form:"down"`                                                                                                                                             // Download traffic in bytes
	Total                int64                `json:"total" form:"total"`                                                                                                                                           // Total traffic limit in bytes
	AllTime              int64                `json:"allTime" form:"allTime" gorm:"default:0" example:"3145728"`                                                                                                    // All-time traffic usage
	Remark               string               `json:"remark" form:"remark" example:"VLESS-443"`                                                                                                                     // Human-readable remark
	Enable               bool                 `json:"enable" form:"enable" gorm:"index:idx_enable_traffic_reset,priority:1" example:"true"`                                                                         // Whether the inbound is enabled
	QuotaDisabled        bool                 `json:"-" form:"-" gorm:"not null;default:false"`                                                                                                                     // Disabled automatically by the inbound traffic quota
	ExpiryTime           int64                `json:"expiryTime" form:"expiryTime"`                                                                                                                                 // Expiration timestamp
	TrafficReset         string               `json:"trafficReset" form:"trafficReset" gorm:"default:never;index:idx_enable_traffic_reset,priority:2" validate:"omitempty,oneof=never hourly daily weekly monthly"` // Traffic reset schedule
	LastTrafficResetTime int64                `json:"lastTrafficResetTime" form:"lastTrafficResetTime" gorm:"default:0"`                                                                                            // Last traffic reset timestamp
	ClientStats          []xray.ClientTraffic `gorm:"foreignKey:InboundId;references:Id" json:"clientStats" form:"clientStats"`                                                                                     // Client traffic statistics

	// Xray configuration fields
	Listen         string   `json:"listen" form:"listen"`
	Port           int      `json:"port" form:"port" validate:"gte=0,lte=65535" example:"443"`
	Protocol       Protocol `json:"protocol" form:"protocol" validate:"required,oneof=vmess vless trojan shadowsocks wireguard hysteria hysteria2 http mixed tunnel tun" example:"vless"`
	Settings       string   `json:"settings" form:"settings"`
	StreamSettings string   `json:"streamSettings" form:"streamSettings"`
	Tag            string   `json:"tag" form:"tag" gorm:"unique" example:"in-443-tcp"`
	Sniffing       string   `json:"sniffing" form:"sniffing"`
}

// OutboundTraffics tracks traffic statistics for Xray outbound connections.
type OutboundTraffics struct {
	Id    int    `json:"id" form:"id" gorm:"primaryKey;autoIncrement"`
	Tag   string `json:"tag" form:"tag" gorm:"unique"`
	Up    int64  `json:"up" form:"up" gorm:"default:0"`
	Down  int64  `json:"down" form:"down" gorm:"default:0"`
	Total int64  `json:"total" form:"total" gorm:"default:0"`
}

// InboundClientIps stores IP addresses associated with inbound clients for access control.
type InboundClientIps struct {
	Id          int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ClientEmail string `json:"clientEmail" form:"clientEmail" gorm:"unique"`
	Ips         string `json:"ips" form:"ips"`
}

// HistoryOfSeeders tracks which database seeders have been executed to prevent re-running.
type HistoryOfSeeders struct {
	Id         int    `json:"id" gorm:"primaryKey;autoIncrement"`
	SeederName string `json:"seederName"`
}

// SchemaMigration records idempotent database migration applications.
type SchemaMigration struct {
	Version    string `json:"version" gorm:"primaryKey;size:32"`
	Name       string `json:"name" gorm:"not null"`
	Checksum   string `json:"checksum"`
	AppliedAt  int64  `json:"appliedAt" gorm:"autoCreateTime;column:applied_at"`
	DurationMs int64  `json:"durationMs" gorm:"column:duration_ms"`
	Status     string `json:"status" gorm:"not null;default:applied"`
}

// MigrationEvent records migration attempts for audit and rollback planning.
type MigrationEvent struct {
	Id         int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Version    string `json:"version" gorm:"index;not null"`
	Direction  string `json:"direction" gorm:"not null"`
	StartedAt  int64  `json:"startedAt" gorm:"autoCreateTime;column:started_at"`
	FinishedAt int64  `json:"finishedAt" gorm:"column:finished_at"`
	Status     string `json:"status" gorm:"not null"`
	Error      string `json:"error"`
	BackupPath string `json:"backupPath" gorm:"column:backup_path"`
}

// GenXrayInboundConfig generates an Xray inbound configuration from the Inbound model.
func (i *Inbound) GenXrayInboundConfig() *xray.InboundConfig {
	config, err := i.BuildXrayInboundConfig()
	if err != nil {
		return nil
	}
	return config
}

// BuildXrayInboundConfig builds a runtime-only view without mutating the
// stored model. Callers that manage a live core must surface conversion errors.
func (i *Inbound) BuildXrayInboundConfig() (*xray.InboundConfig, error) {
	listen := i.Listen
	// Default to 0.0.0.0 (all interfaces) when listen is empty
	// This ensures proper dual-stack IPv4/IPv6 binding in systems where bindv6only=0
	if listen == "" {
		listen = "0.0.0.0"
	}
	listenJSON, err := json.Marshal(listen)
	if err != nil {
		return nil, err
	}
	settings, stream, _, err := xraycompat.NormalizeInbound(string(i.Protocol.XrayProtocol()), i.Settings, i.StreamSettings)
	if err != nil {
		return nil, fmt.Errorf("inbound %q: %w", i.Tag, err)
	}
	stream, err = xraycompat.InboundRuntimeStream(stream)
	if err != nil {
		return nil, fmt.Errorf("inbound %q stream: %w", i.Tag, err)
	}
	return &xray.InboundConfig{
		Listen:         json_util.RawMessage(listenJSON),
		Port:           i.Port,
		Protocol:       string(i.Protocol.XrayProtocol()),
		Settings:       json_util.RawMessage(settings),
		StreamSettings: json_util.RawMessage(stream),
		Tag:            i.Tag,
		Sniffing:       json_util.RawMessage(i.Sniffing),
	}, nil
}

// Setting stores key-value configuration settings for the SuperXray panel.
type Setting struct {
	Id    int    `json:"id" form:"id" gorm:"primaryKey;autoIncrement"`
	Key   string `json:"key" form:"key"`
	Value string `json:"value" form:"value"`
}

type CustomGeoResource struct {
	Id            int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Type          string `json:"type" gorm:"not null;uniqueIndex:idx_custom_geo_type_alias;column:geo_type"`
	Alias         string `json:"alias" gorm:"not null;uniqueIndex:idx_custom_geo_type_alias"`
	Url           string `json:"url" gorm:"not null"`
	LocalPath     string `json:"localPath" gorm:"column:local_path"`
	LastUpdatedAt int64  `json:"lastUpdatedAt" gorm:"default:0;column:last_updated_at"`
	LastModified  string `json:"lastModified" gorm:"column:last_modified"`
	CreatedAt     int64  `json:"createdAt" gorm:"autoCreateTime;column:created_at"`
	UpdatedAt     int64  `json:"updatedAt" gorm:"autoUpdateTime;column:updated_at"`
}

// Client represents a client configuration for Xray inbounds with traffic limits and settings.
type Client struct {
	ID         string `json:"id,omitempty"`                 // Unique client identifier
	Method     string `json:"method,omitempty"`             // Shadowsocks client cipher
	Security   string `json:"security"`                     // Security method (e.g., "auto", "aes-128-gcm")
	Password   string `json:"password,omitempty"`           // Client password
	Flow       string `json:"flow,omitempty"`               // Flow control (XTLS)
	Auth       string `json:"auth,omitempty"`               // Auth password (Hysteria)
	Email      string `json:"email"`                        // Client email identifier
	LimitIP    int    `json:"limitIp"`                      // IP limit for this client
	TotalGB    int64  `json:"totalGB" form:"totalGB"`       // Total traffic limit in GB
	ExpiryTime int64  `json:"expiryTime" form:"expiryTime"` // Expiration timestamp
	Enable     bool   `json:"enable" form:"enable"`         // Whether the client is enabled
	TgID       int64  `json:"tgId" form:"tgId"`             // Telegram user ID for notifications
	SubID      string `json:"subId" form:"subId"`           // Subscription identifier
	Comment    string `json:"comment" form:"comment"`       // Client comment
	Reset      int    `json:"reset" form:"reset"`           // Reset period in days
	CreatedAt  int64  `json:"created_at,omitempty"`         // Creation timestamp
	UpdatedAt  int64  `json:"updated_at,omitempty"`         // Last update timestamp
}
