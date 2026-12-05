package admin

import (
	"fmt"
	"io/fs"
	"regexp"

	"rf4server/internal/i18n"
)

var adminMessages = func() i18n.Catalog {
	resources := map[string][]byte{}
	for _, spec := range langSpecs {
		data, err := fs.ReadFile(webRoot, "web/app/locales/"+spec.code+".json")
		if err != nil {
			panic(err)
		}
		resources[spec.code] = data
	}
	return i18n.MustLoad(resources)
}()

var messageVariable = regexp.MustCompile(`\{(\w+)\}`)

func adminText(language, key string, variables map[string]any) string {
	text := adminMessages.Text(language, i18n.MessageID(key))
	return messageVariable.ReplaceAllStringFunc(text, func(placeholder string) string {
		if value, ok := variables[placeholder[1:len(placeholder)-1]]; ok {
			return fmt.Sprint(value)
		}
		return placeholder
	})
}

type localizedMessage struct {
	Key       string
	Variables map[string]any
}

func apiMessage(key string, variables ...map[string]any) localizedMessage {
	message := localizedMessage{Key: key}
	if len(variables) > 0 {
		message.Variables = variables[0]
	}
	return message
}

func (message localizedMessage) Error() string {
	return adminText(defaultLang, message.Key, message.Variables)
}
