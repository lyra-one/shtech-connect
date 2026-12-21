// Modified by shtech-connect on 2026-12-21 (AGPL-3.0); see PATCHES.md.
package auth

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/mythologyli/zju-connect/log"
)

type TrustedDevice struct {
	ID           string `json:"id"`
	DeviceName   string `json:"deviceName"`
	DeviceType   string `json:"deviceType"`
	OS           string `json:"os"`
	OSVersion    string `json:"osVersion"`
	LastLoginIP  string `json:"lastLoginIp"`
	OnlineStatus bool   `json:"onlineStatus"`
}

type TrustDeviceConfig struct {
	Enable         bool `json:"enable"`
	EnableSelfBind int  `json:"enableSelfBind"`
	Limit          int  `json:"limit"`
	PCLimit        int  `json:"pcLimit"`
	MobileLimit    int  `json:"mobileLimit"`
}

type QueryDeviceResult struct {
	SelfID                  string            `json:"selfId"`
	DeviceTrusted           bool              `json:"deviceTrusted"`
	CurrentTrustStatus      *int              `json:"currentTrustStatus,omitempty"`
	CurrentTrustDeviceCount int               `json:"currentTrustDeviceCount,omitempty"`
	MaxDeviceCount          int               `json:"maxDeviceCount,omitempty"`
	TrustDeviceConfig       TrustDeviceConfig `json:"trustDeviceConfig,omitempty"`
	Devices                 []TrustedDevice   `json:"data,omitempty"`
}

// IsTrusted handles both upstream boolean deviceTrusted and ShanghaiTech's
// integer currentTrustStatus (1 = trusted, 0 = untrusted) as well as selfId
// membership in the trusted device list.
func (r *QueryDeviceResult) IsTrusted() bool {
	if r == nil {
		return false
	}
	if r.DeviceTrusted {
		return true
	}
	if r.CurrentTrustStatus != nil && *r.CurrentTrustStatus == 1 {
		return true
	}
	if r.SelfID != "" {
		for _, d := range r.Devices {
			if d.ID == r.SelfID {
				return true
			}
		}
	}
	return false
}

func (s *Session) QueryDevice() (*QueryDeviceResult, error) {
	log.Println("Perform GET /passport/v1/security/queryDevice")

	u := s.baseURL + "/passport/v1/security/queryDevice"
	params := WithSharedParams(url.Values{
		"status": {"trust"}, // can be "trust" or "untrust" but no need
	})
	req, _ := http.NewRequest("GET", u+"?"+params.Encode(), nil)
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Content-Type", "application/json;charset=utf-8")
	req.Header.Set("x-csrf-token", s.csrfToken)
	req.Header.Set("x-sdp-traceid", s.randSdpId())

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)
	body, _ := io.ReadAll(resp.Body)
	log.DebugPrintf("Received query device: %s", string(body))

	var re struct {
		Code    int               `json:"code"`
		Message string            `json:"message"`
		Data    QueryDeviceResult `json:"data"`
	}
	err = json.Unmarshal(body, &re)
	if err != nil {
		return nil, err
	}
	log.DebugPrintf("Parsed query device: %+v", re)

	if re.Code != 0 {
		log.Printf("queryDevice failed with code %d: %s", re.Code, re.Message)
		return nil, fmt.Errorf("queryDevice failed with code %d: %s", re.Code, re.Message)
	}

	result := re.Data
	return &result, nil
}

func (s *Session) TrustDevice(idList []string) error {
	log.Println("Perform POST /passport/v1/security/trustDevice")

	u := s.baseURL + "/passport/v1/security/trustDevice"
	payload := map[string]interface{}{
		"idList": idList,
	}
	bdy, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", u+"?"+WithSharedParams(nil).Encode(), bytes.NewReader(bdy))
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Content-Type", "application/json;charset=utf-8")
	req.Header.Set("x-csrf-token", s.csrfToken)
	req.Header.Set("x-sdp-traceid", s.randSdpId())

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)
	body, _ := io.ReadAll(resp.Body)
	log.DebugPrintf("Received trust device: %s", string(body))

	var re struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	err = json.Unmarshal(body, &re)
	if err != nil {
		return err
	}
	log.DebugPrintf("Parsed trust device: %+v", re)

	if re.Code != 0 {
		log.Printf("trustDevice failed with code %d: %s", re.Code, re.Message)
		return fmt.Errorf("trustDevice failed with code %d: %s", re.Code, re.Message)
	}

	return nil
}

func (s *Session) UntrustDevice(idList []string) error {
	log.Println("Perform POST /passport/v1/security/untrustDevice")

	u := s.baseURL + "/passport/v1/security/untrustDevice"
	payload := map[string]interface{}{
		"idList": idList,
	}
	bdy, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", u+"?"+WithSharedParams(nil).Encode(), bytes.NewReader(bdy))
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Content-Type", "application/json;charset=utf-8")
	req.Header.Set("x-csrf-token", s.csrfToken)
	req.Header.Set("x-sdp-traceid", s.randSdpId())

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)
	body, _ := io.ReadAll(resp.Body)
	log.DebugPrintf("Received untrust device: %s", string(body))

	var re struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	err = json.Unmarshal(body, &re)
	if err != nil {
		return err
	}
	log.DebugPrintf("Parsed untrust device: %+v", re)

	if re.Code != 0 {
		log.Printf("untrustDevice failed with code %d: %s", re.Code, re.Message)
		return fmt.Errorf("untrustDevice failed with code %d: %s", re.Code, re.Message)
	}

	return nil
}
