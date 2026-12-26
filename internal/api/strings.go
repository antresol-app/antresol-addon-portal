package api

import "strings"

// english is what the Russian messages and labels read on an English
// profile.
var english = map[string]string{
	"Недоступно для этого профиля":               "Not available for this profile",
	"Недостаточно прав":                          "Not allowed",
	"Ссылка провайдера не задана":                "No provider link is set",
	"Это не ссылка вида portal::[key:…]http://…": "This is not a link of the form portal::[key:…]http://…",
	"Не найдено":                                 "Not found",
	"Неверный запрос":                            "Bad request",
	"Провайдер отклонил запрос":                  "The provider refused the request",
	"Провайдер не отвечает":                      "The provider does not answer",
	"Непонятный ответ провайдера":                "The provider's answer is not understood",
	"Идёт слишком много просмотров":              "Too many streams at once",
	"Видео не открывается":                       "The video does not open",
	"Внутренняя ошибка":                          "Internal error",
	"Авто":                                       "Auto",
	"Провайдер":                                  "Provider",
	"У провайдера этого нет":                     "The provider does not have it",
	"Версия":      "Version",
	"Обычная":     "Standard",
	"Смотреть":    "Watch",
	"Сезон":       "Season",
	"Серия":       "Episode",
	"Просмотрено": "Watched",
	"мин":         "min",
}

// tr is msg (written in Russian) in lang.
func tr(lang, msg string) string {
	if strings.HasPrefix(lang, "en") {
		if e, ok := english[msg]; ok {
			return e
		}
	}
	return msg
}
