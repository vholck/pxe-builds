package main

import (
	"runtime"
	"time"
)

// The ui's records about itself: build-info/ui/build.json and settings.json
// in its own data directory, in the format every image uses (the repository's
// README.md, "Build and settings records"). Written once at start, through
// internal/store like everything else this program writes.

const ownImage = "ui"

// settingDefaults: the program's own default of each of its variables
// (settingNames), as loadConfig applies it. "" where an empty value has a
// meaning of its own, which the effect then says.
var settingDefaults = map[string]string{
	"UI_ENABLED": "0", "UI_PORT": "8082", "UI_INSTANCE_NAME": "", "UI_INSTANCE_COLOUR": "#3a6ea5",
	"UI_PEERS": "", "UI_CLIENTS": "", "LAN_SUBNET": "", "UI_HIDE_MACS": "", "UI_MENU": "1", "MATCHBOX_ENABLED": "",
	"UI_MATCHBOX_URL": "http://127.0.0.1:8080", "PUID": "500", "PGID": "500",
}

// ownBuildRecord: what this program was built from. The program is the
// repository's own code, so "built_by" names its source; the one component
// from outside is the Go toolchain (it uses only the standard library).
func ownBuildRecord() BuildRecord {
	return BuildRecord{
		Format:  recordFormat,
		Image:   ownImage,
		BuiltBy: BuiltBy{Repository: builtRepository, Commit: builtCommit, Run: builtRun},
		Components: []Component{{
			Name: "Go", Source: "https://go.dev/", Version: runtime.Version(),
			Patches: []string{}, Options: []Option{},
		}},
	}
}

// ownSettingsRecord: the variables this program started with. A variable
// that is not set is recorded with the default that is then used.
func (a *App) ownSettingsRecord() SettingsRecord {
	r := SettingsRecord{Format: recordFormat, Image: ownImage, Started: a.started.UTC().Truncate(time.Second), Settings: []Setting{}}
	for _, row := range a.settings() {
		value, def := row.Value, settingDefaults[row.Name]
		if !row.Set {
			value = def
		}
		r.Settings = append(r.Settings, Setting{Name: row.Name, Value: &value, Default: &def, Effect: row.Effect})
	}
	return r
}

func (a *App) writeOwnRecords() error {
	st, err := a.store.Sub("build-info/" + ownImage)
	if err != nil {
		return err
	}
	if err := st.Save(buildFile, ownBuildRecord()); err != nil {
		return err
	}
	return st.Save(settingsFile, a.ownSettingsRecord())
}
