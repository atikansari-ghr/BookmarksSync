package backup

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// ShareSettings describes a network share destination entered in the web UI.
// SMB shares are reached directly by the bundled rclone (no operating-system
// mount). NFS shares are mounted on the host by the optional share helper.
//
// Password is write-only: it is accepted from the administrator, sealed with
// the instance key and never returned, logged or stored in plain text.
type ShareSettings struct {
	Host        string   `json:"host"`
	Port        int      `json:"port,omitempty"`
	Share       string   `json:"share,omitempty"`
	Export      string   `json:"export,omitempty"`
	Folder      string   `json:"folder,omitempty"`
	Username    string   `json:"username,omitempty"`
	Domain      string   `json:"domain,omitempty"`
	Password    string   `json:"password,omitempty"`
	HasPassword bool     `json:"hasPassword,omitempty"`
	NFSVersion  string   `json:"nfsVersion,omitempty"`
	Options     []string `json:"options,omitempty"`
}

// Sealer protects share passwords with the instance key.
type Sealer interface {
	Seal(plain []byte, binding string) ([]byte, error)
	Open(sealed []byte, binding string) ([]byte, error)
}

func sharePasswordBinding(destinationID string) string {
	return "bookmarksync-backup-share-password:v1:" + destinationID
}

var (
	shareHostName  = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,62})(\.[A-Za-z0-9]([A-Za-z0-9-]{0,62}))*\.?$`)
	smbShareName   = regexp.MustCompile(`^[^\\/:*?"<>|\[\]+=;,\x00-\x1f\x7f]{1,80}$`)
	smbDomainName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	shareFolderSeg = regexp.MustCompile(`^[^\\/:*?"<>|\x00-\x1f\x7f]{1,255}$`)
	nfsExportPath  = regexp.MustCompile(`^/[A-Za-z0-9._@+ ,~-]*(/[A-Za-z0-9._@+ ,~-]+)*$`)
	nfsVersions    = map[string]bool{"": true, "3": true, "4": true, "4.1": true, "4.2": true}
	// nfsOptionValues lists the extra NFS mount options an administrator may pick.
	// Everything else (including uid/gid tricks, exec or suid) is refused; the
	// helper always adds nosuid,nodev,noexec itself.
	nfsOptionValues = map[string]bool{
		"hard": true, "soft": true, "nolock": true, "proto=tcp": true, "proto=udp": true,
		"sec=sys": true, "noatime": true, "nconnect=2": true, "nconnect=4": true, "nconnect=8": true,
		"timeo=50": true, "timeo=150": true, "timeo=600": true, "retrans=2": true, "retrans=3": true, "retrans=5": true,
	}
)

// NFSOptionChoices returns the extra NFS options the UI may offer, sorted.
func NFSOptionChoices() []string {
	return []string{"hard", "soft", "nolock", "noatime", "proto=tcp", "proto=udp", "sec=sys", "nconnect=2", "nconnect=4", "nconnect=8", "timeo=50", "timeo=150", "timeo=600", "retrans=2", "retrans=3", "retrans=5"}
}

func validShareHost(host string) bool {
	if host == "" || len(host) > 253 || strings.HasPrefix(host, "-") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.To4() != nil || !strings.Contains(host, "%")
	}
	return shareHostName.MatchString(host)
}

func validShareText(value string, max int) bool {
	return len([]rune(value)) <= max && strings.IndexFunc(value, unicode.IsControl) < 0
}

func normalizeShareFolder(folder string) (string, error) {
	folder = strings.Trim(strings.ReplaceAll(folder, `\`, "/"), "/")
	if folder == "" {
		return "", nil
	}
	if len(folder) > 512 {
		return "", errors.New("share folder is too long")
	}
	parts := strings.Split(folder, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.TrimSpace(part) != part || !shareFolderSeg.MatchString(part) {
			return "", errors.New("share folder must be a relative path without parent references")
		}
	}
	return strings.Join(parts, "/"), nil
}

// normalizeShare validates the settings for kind and returns the cleaned
// settings with their canonical reference. It never touches Password beyond
// checking its length and characters.
func normalizeShare(kind DestinationKind, in *ShareSettings) (ShareSettings, string, error) {
	if in == nil {
		return ShareSettings{}, "", errors.New("share settings are required")
	}
	s := *in
	s.Host = strings.TrimSpace(s.Host)
	s.HasPassword = false
	if !validShareHost(s.Host) {
		return ShareSettings{}, "", errors.New("share server must be a host name or IP address")
	}
	if s.Port < 0 || s.Port > 65535 {
		return ShareSettings{}, "", errors.New("share port is invalid")
	}
	folder, err := normalizeShareFolder(s.Folder)
	if err != nil {
		return ShareSettings{}, "", err
	}
	s.Folder = folder
	hostPart := s.Host
	if strings.Contains(hostPart, ":") {
		hostPart = "[" + hostPart + "]"
	}
	switch kind {
	case DestinationSMB:
		s.Share = strings.TrimSpace(strings.Trim(s.Share, `\/`))
		s.Username = strings.TrimSpace(s.Username)
		s.Domain = strings.TrimSpace(s.Domain)
		if !smbShareName.MatchString(s.Share) || strings.HasPrefix(s.Share, "-") || strings.TrimSpace(s.Share) != s.Share {
			return ShareSettings{}, "", errors.New("SMB share name is invalid")
		}
		if s.Username == "" || !validShareText(s.Username, 104) || strings.ContainsAny(s.Username, `"/\[]:;|=,+*?<>`) {
			return ShareSettings{}, "", errors.New("SMB user name is invalid")
		}
		if s.Domain != "" && !smbDomainName.MatchString(s.Domain) {
			return ShareSettings{}, "", errors.New("SMB domain is invalid")
		}
		if len(s.Password) > 256 || strings.IndexFunc(s.Password, unicode.IsControl) >= 0 {
			return ShareSettings{}, "", errors.New("SMB password is invalid")
		}
		s.Export, s.NFSVersion, s.Options = "", "", nil
		ref := "//" + hostPart
		if s.Port != 0 && s.Port != 445 {
			ref += ":" + strconv.Itoa(s.Port)
		} else {
			s.Port = 0
		}
		ref += "/" + s.Share
		if s.Folder != "" {
			ref += "/" + s.Folder
		}
		return s, ref, nil
	case DestinationNFSShare:
		s.Export = strings.TrimSpace(s.Export)
		if s.Export != "/" {
			s.Export = strings.TrimRight(s.Export, "/")
		}
		if len(s.Export) > 512 || !nfsExportPath.MatchString(s.Export) || strings.Contains("/"+s.Export+"/", "/../") || strings.Contains("/"+s.Export+"/", "/./") {
			return ShareSettings{}, "", errors.New("NFS export must be an absolute path such as /volume1/backups")
		}
		if !nfsVersions[s.NFSVersion] {
			return ShareSettings{}, "", errors.New("NFS version is invalid")
		}
		seen := map[string]bool{}
		options := make([]string, 0, len(s.Options))
		for _, option := range s.Options {
			if !nfsOptionValues[option] {
				return ShareSettings{}, "", errors.New("NFS mount option is not allowed")
			}
			if !seen[option] {
				seen[option] = true
				options = append(options, option)
			}
		}
		if seen["hard"] && seen["soft"] || seen["proto=tcp"] && seen["proto=udp"] {
			return ShareSettings{}, "", errors.New("NFS mount options conflict")
		}
		if len(options) == 0 {
			options = nil
		}
		s.Options = options
		s.Share, s.Username, s.Domain, s.Password = "", "", "", ""
		if s.Port == 2049 {
			s.Port = 0
		}
		ref := hostPart + ":" + s.Export
		if s.Folder != "" {
			ref = strings.TrimSuffix(ref, "/") + "/" + s.Folder
		}
		return s, ref, nil
	default:
		return ShareSettings{}, "", errors.New("destination type has no share settings")
	}
}

func encodeShareSettings(s *ShareSettings) (string, error) {
	if s == nil {
		return "", nil
	}
	stored := *s
	stored.Password, stored.HasPassword = "", false
	raw, err := json.Marshal(stored)
	return string(raw), err
}

func decodeShareSettings(raw string) (*ShareSettings, error) {
	if raw == "" {
		return nil, nil
	}
	var s ShareSettings
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return nil, errors.New("stored share settings are unreadable")
	}
	s.Password, s.HasPassword = "", false
	return &s, nil
}

// rcloneObscure produces the reversible "obscured" form rclone expects for
// password options. It is not encryption (the key is public in rclone); it only
// keeps the value out of plain sight in the child process environment, which is
// visible solely to this service account.
func rcloneObscure(plain string) (string, error) {
	block, err := aes.NewCipher(rcloneObscureKey[:])
	if err != nil {
		return "", err
	}
	out := make([]byte, aes.BlockSize+len(plain))
	iv := out[:aes.BlockSize]
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	cipher.NewCTR(block, iv).XORKeyStream(out[aes.BlockSize:], []byte(plain))
	return base64.RawURLEncoding.EncodeToString(out), nil
}

// rcloneObscureKey is rclone's fixed obscure key (fs/config/obscure).
var rcloneObscureKey = [32]byte{
	0x9c, 0x93, 0x5b, 0x48, 0x73, 0x0a, 0x55, 0x4d,
	0x6b, 0xfd, 0x7c, 0x63, 0xc8, 0x86, 0xa9, 0x2b,
	0xd3, 0x90, 0x19, 0x8e, 0xb8, 0x12, 0x8a, 0xfb,
	0xf4, 0xde, 0x16, 0x2b, 0x8b, 0x95, 0xf6, 0x38,
}

// smbRemoteName is the on-the-fly rclone remote defined through environment
// variables for one SMB destination operation.
const smbRemoteName = "bookmarksyncsmb"

// SMBDriver publishes archives to an SMB/CIFS share with the bundled rclone
// SMB client. No operating-system mount or extra privilege is needed.
type SMBDriver struct {
	Rclone RcloneDriver
	Sealer Sealer
}

func (d SMBDriver) prepare(destination Destination) (RcloneDriver, string, error) {
	if destination.Kind != DestinationSMB {
		return RcloneDriver{}, "", errors.New("SMB destination is invalid")
	}
	share, ref, err := normalizeShare(DestinationSMB, destination.Share)
	if err != nil || (destination.Reference != "" && destination.Reference != ref) {
		return RcloneDriver{}, "", errors.New("SMB destination is invalid")
	}
	password := share.Password
	if password == "" && len(destination.sealedSecret) > 0 {
		if d.Sealer == nil || destination.ID == "" {
			return RcloneDriver{}, "", errors.New("SMB password cannot be unsealed")
		}
		plain, err := d.Sealer.Open(destination.sealedSecret, sharePasswordBinding(destination.ID))
		if err != nil {
			return RcloneDriver{}, "", errors.New("SMB password cannot be unsealed")
		}
		password = string(plain)
		for i := range plain {
			plain[i] = 0
		}
	}
	prefix := "RCLONE_CONFIG_" + strings.ToUpper(smbRemoteName) + "_"
	env := []string{prefix + "TYPE=smb", prefix + "HOST=" + share.Host, prefix + "USER=" + share.Username}
	if share.Port != 0 {
		env = append(env, prefix+"PORT="+strconv.Itoa(share.Port))
	}
	if share.Domain != "" {
		env = append(env, prefix+"DOMAIN="+share.Domain)
	}
	if password != "" {
		obscured, err := rcloneObscure(password)
		if err != nil {
			return RcloneDriver{}, "", errors.New("SMB password cannot be prepared")
		}
		env = append(env, prefix+"PASS="+obscured)
	}
	driver := d.Rclone
	driver.env = env
	remote := smbRemoteName + ":" + share.Share
	if share.Folder != "" {
		remote += "/" + share.Folder
	}
	return driver, remote, nil
}

func (d SMBDriver) Test(ctx context.Context, destination Destination) error {
	driver, remote, err := d.prepare(destination)
	if err != nil {
		return err
	}
	return driver.testReference(ctx, remote)
}

func (d SMBDriver) Publish(ctx context.Context, destination Destination, sourcePath, name string) error {
	driver, remote, err := d.prepare(destination)
	if err != nil {
		return err
	}
	return driver.publishReference(ctx, remote, sourcePath, name)
}

func (d SMBDriver) Delete(ctx context.Context, destination Destination, name string) error {
	driver, remote, err := d.prepare(destination)
	if err != nil {
		return err
	}
	return driver.deleteReference(ctx, remote, name)
}

var _ DestinationDriver = SMBDriver{}
