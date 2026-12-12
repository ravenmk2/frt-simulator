package store

import "time"

type Config struct {
	Broker         string         `json:"broker"`
	Username       string         `json:"username"`
	Password       string         `json:"password,omitempty"`
	IP             string         `json:"ip"`
	Model          string         `json:"model"`
	Version        string         `json:"version"`
	Topic          string         `json:"topic"`
	OnlineTopic    string         `json:"onlineTopic"`
	HeartbeatTopic string         `json:"heartbeatTopic"`
	KeepAlive      int            `json:"keepAlive"`
	Heartbeat      int            `json:"heartbeat"`
	QoS            byte           `json:"qos"`
	Clean          bool           `json:"clean"`
	Reconnect      int            `json:"reconnect"`
	OnlineRetry    int            `json:"onlineRetry"`
	Upload         int            `json:"upload"`
	Stranger       bool           `json:"stranger"`
	Direction      string         `json:"direction"`
	Resume         bool           `json:"resume"`
	BeginTime      string         `json:"beginTime"`
	AckTimeout     int            `json:"ackTimeout"`
	Threshold      float64        `json:"threshold"`
	Reset          int            `json:"reset"`
	SnapReset      int            `json:"snapReset"`
	DoorMode       int            `json:"doorMode"`
	Offset         int64          `json:"offset"`
	DelayMs        int            `json:"delayMs"`
	RebootMs       int            `json:"rebootMs"`
	SimilarityMin  float64        `json:"similarityMin"`
	SimilarityMax  float64        `json:"similarityMax"`
	MQTTExtra      map[string]any `json:"mqttExtra,omitempty"`
	DoorExtra      map[string]any `json:"doorExtra,omitempty"`
}

type Device struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	GroupID    string `json:"groupId"`
	TemplateID string `json:"templateId"`
	Config     Config `json:"config"`
	Enabled    bool   `json:"enabled"`
	State      string `json:"state"`
	Error      string `json:"error"`
	Persons    int    `json:"persons"`
}

type Person struct {
	CustomID  string         `json:"customId"`
	Name      string         `json:"name"`
	PersonID  int64          `json:"personId"`
	Type      int            `json:"type"`
	Start     string         `json:"start"`
	End       string         `json:"end"`
	Blob      string         `json:"blob"`
	Source    string         `json:"source"`
	UpdatedAt time.Time      `json:"updatedAt"`
	Info      map[string]any `json:"info,omitempty"`
	Pic       string         `json:"pic,omitempty"`
	PicURI    string         `json:"picURI,omitempty"`
}

type Recognition struct {
	Progress   *TaskProgress `json:"-"`
	CustomID   string        `json:"customId"`
	Status     int           `json:"status"`
	Similarity float64       `json:"similarity"`
	Direction  string        `json:"direction"`
	Time       time.Time     `json:"time"`
	Picture    *bool         `json:"picture"`
	Pic        string        `json:"pic,omitempty"`
	Offline    bool          `json:"offline"`
}

// TaskProgress is internal-only. A task's next position commits with its event.
type TaskProgress struct {
	ID   int64
	Data string
}

type Record struct {
	ID         int64          `json:"id"`
	DeviceID   string         `json:"deviceId"`
	Kind       string         `json:"kind"`
	CustomID   string         `json:"customId"`
	Name       string         `json:"name"`
	PersonID   int64          `json:"personId"`
	Type       int            `json:"type"`
	Status     int            `json:"status"`
	Similarity float64        `json:"similarity"`
	Direction  string         `json:"direction"`
	Time       time.Time      `json:"time"`
	Blob       string         `json:"blob"`
	State      string         `json:"state"`
	Attempts   int            `json:"attempts"`
	LatencyMs  int64          `json:"latencyMs"`
	Info       map[string]any `json:"info,omitempty"`
}

type Message struct {
	Bytes     int       `json:"-"`
	Time      time.Time `json:"time"`
	DeviceID  string    `json:"deviceId"`
	Topic     string    `json:"topic"`
	Direction string    `json:"direction"`
	Payload   string    `json:"payload"`
	Operator  string    `json:"operator"`
}
