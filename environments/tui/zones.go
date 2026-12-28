package envtui

import "strconv"

const (
	zoneLatest  = "latest"
	zoneConfirm = "confirm"
	zoneCancel  = "cancel"
)

func zoneRow(prefix string, index int) string {
	return prefix + "row/" + strconv.Itoa(index)
}

func zoneRestart(prefix string, index int) string {
	return prefix + "restart/" + strconv.Itoa(index)
}

func zoneKey(prefix string, key string) string {
	return prefix + "key/" + key
}
