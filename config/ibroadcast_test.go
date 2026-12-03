package config

import "testing"

func TestLoadIBroadcast(t *testing.T) {
	tests := []struct {
		name      string
		env       map[string]string
		toml      string
		wantIsSet bool
		want      IBroadcastConfig
	}{
		{name: "absent"},
		{
			name: "section without client_id is not set",
			toml: "[ibroadcast]\nbitrate = \"orig\"\n",
			want: IBroadcastConfig{Bitrate: "orig"},
		},
		{
			name:      "client_id enables",
			toml:      "[ibroadcast]\nclient_id = \"abc123\"\n",
			wantIsSet: true,
			want:      IBroadcastConfig{ClientID: "abc123"},
		},
		{
			name:      "every key",
			toml:      "[ibroadcast]\nclient_id = \"abc123\"\nclient_secret = \"s#cret\"\nbitrate = \"128\"\n",
			wantIsSet: true,
			want:      IBroadcastConfig{ClientID: "abc123", ClientSecret: "s#cret", Bitrate: "128"},
		},
		{
			name:      "client_id from the environment",
			env:       map[string]string{"IB_CLIENT_ID": "from-env"},
			toml:      "[ibroadcast]\nclient_id = \"$IB_CLIENT_ID\"\n",
			wantIsSet: true,
			want:      IBroadcastConfig{ClientID: "from-env"},
		},
		{
			name: "blank client_id is not set",
			toml: "[ibroadcast]\nclient_id = \"  \"\n",
			want: IBroadcastConfig{ClientID: "  "},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			cfg := loadConfigText(t, tt.toml)
			if got := cfg.IBroadcast.IsSet(); got != tt.wantIsSet {
				t.Errorf("IsSet() = %v, want %v", got, tt.wantIsSet)
			}
			if cfg.IBroadcast != tt.want {
				t.Errorf("IBroadcast = %+v, want %+v", cfg.IBroadcast, tt.want)
			}
		})
	}
}
