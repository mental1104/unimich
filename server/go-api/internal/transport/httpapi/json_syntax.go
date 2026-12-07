package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/adapters/jsonsyntax"
)

// jsonBodySyntaxMessage 对已解码data保留原严格body-parser诊断，空正文仍按原特例接受。
func jsonBodySyntaxMessage(data []byte) json.RawMessage { return jsonsyntax.BodyMessage(data) }
