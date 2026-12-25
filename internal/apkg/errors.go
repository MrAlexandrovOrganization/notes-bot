package apkg

// User-facing diagnostics never contain data from the package or the host.
type importError string

func (e importError) Error() string { return string(e) }

const (
	errArchive   = importError("Повреждённый или неподдерживаемый пакет Anki. Выберите колоду .apkg.")
	errVersion   = importError("Неизвестная версия Anki. Экспортируйте .apkg с поддержкой старых версий.")
	errBasic     = importError("Нужен Basic с одним шаблоном, полями Front, Back и необязательным Source. Cloze и обратные карточки не поддерживаются.")
	errMedia     = importError("Вложения, скрипты и встроенное медиа пока не поддерживаются. Выберите текстовую колоду.")
	errSize      = importError("Слишком большая колода. Допустимо до 16 МиБ пакета и базы, 5000 карточек, 4 МиБ текста и 64 КиБ на карточку.")
	errDuplicate = importError("В пакете несколько карточек с одним GUID. Проверьте идентификаторы и шаблоны.")
)
