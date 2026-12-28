package apkg

// User-facing diagnostics never contain data from the package or the host.
type importError string

func (e importError) Error() string { return string(e) }

const (
	errArchive   = importError("Повреждённый или неподдерживаемый пакет Anki. Выберите колоду .apkg.")
	errVersion   = importError("Неизвестная версия Anki. Экспортируйте .apkg с поддержкой старых версий.")
	errBasic     = importError("Неподдерживаемый шаблон или пропуск Anki. Используйте Basic, обратные карточки, простой Cloze или шаблон без скриптов и сложных фильтров.")
	errMedia     = importError("Вложение отсутствует, повреждено или не поддерживается. Допустимы локальные PNG, JPEG и WAV PCM16 до 256 КиБ на файл.")
	errSize      = importError("Слишком большая колода. Допустимо до 16 МиБ пакета и базы, 5000 карточек, 4 МиБ текста и 64 КиБ на карточку.")
	errDuplicate = importError("В пакете повторяется GUID заметки или номер карточки этой заметки.")
)
