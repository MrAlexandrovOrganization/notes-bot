package reviewdemo

// Seed uses synthetic evidence only. References are opaque, never URLs.
func Seed(q *Queue) error {
	yesNo := []Option{{"yes", "Да"}, {"no", "Нет"}}
	categories := []Option{{"city", "Город"}, {"nature", "Природа"}, {"food", "Еда"}}
	noPlace := []Option{{"not_applicable", "Место неприменимо"}}
	cards := []Card{
		{Provider: "diary", Subject: "day-2024-10-24", Kind: "day.in_person", Renderer: "text", Question: "С кем ты виделся в этот день?", Context: "Четверг, 24 октября\nРаботал из дома. Вечером созвонились с друзьями.", Hypothesis: "Учитываются только личные встречи за этот день.", Outcomes: []Option{{"none", "Ни с кем не виделся"}}},
		{Provider: "gallery", Subject: "image-15", Kind: "photo.place", Renderer: "text", Question: "Где сделано это изображение?", Context: "Пятница, 25 октября · 16:40\nИллюстрация горного озера из папки «Загрузки».", Hypothesis: "Если это картинка из интернета, место съёмки можно исключить.", Outcomes: noPlace},
		{Provider: "location", Subject: "visit-01", Kind: "visit.place", Renderer: "choice", Question: "В какой кофейне ты был?", Context: "Суббота, 12 октября · 11:20–12:05\nПосле прогулки зашли за кофе у моста.", Hypothesis: "«Маяк» ближе к остановке. «Зёрна» через дорогу.", Options: []Option{{"cafe-17", "Маяк"}, {"cafe-42", "Зёрна"}}},
		{Provider: "diary", Subject: "meeting-02/person-7", Kind: "attendance", Renderer: "binary", Question: "Вера была на встрече?", Context: "Суббота, 12 октября · 16:00\nОбсуждали макет на веранде. Вера обещала зайти.", Hypothesis: "Вера из дизайн-клуба была приглашена.", Options: yesNo},
		{Provider: "gallery", Subject: "shot-03", Kind: "photo.place", Renderer: "text", Outcomes: noPlace, Question: "Где сделан этот снимок?", Context: "Воскресенье, 13 октября · 09:16\nНа снимке белая башня и лодки у причала.", Hypothesis: "Возможно, это старая набережная."},
		{Provider: "gallery", Subject: "shot-04", Kind: "photo.category", Renderer: "choice", Question: "К какой категории отнести снимок?", Context: "Воскресенье, 13 октября · 12:45\nЧашка кофе на фоне крыш.", Hypothesis: "Галерея предлагает «Еда».", Options: categories},
		{Provider: "diary", Subject: "mentions-05-06", Kind: "same.place", Renderer: "binary", Question: "Речь об одном парке?", Context: "12 октября · «В парке у реки катались на велосипедах».\n13 октября · «Вернулись в Речной парк».", Hypothesis: "Связать только эти два упоминания.", Options: yesNo},
		{Provider: "location", Subject: "visit-07", Kind: "visit.place", Renderer: "choice", Question: "Где прошла тренировка?", Context: "Понедельник, 14 октября · 19:00–20:30\nДве площадки в одном здании.", Hypothesis: "В это время был забронирован корт.", Options: []Option{{"hall-3", "Теннисный корт"}, {"hall-4", "Спортзал"}}},
		{Provider: "diary", Subject: "hike-08/person-12", Kind: "attendance", Renderer: "binary", Question: "Лёша ходил с вами в поход?", Context: "Суббота, 19 октября · 08:00\nВстретились у станции, дошли до озера.", Hypothesis: "Лёша из турклуба был в списке группы.", Options: yesNo},
		{Provider: "gallery", Subject: "shot-09", Kind: "photo.category", Renderer: "choice", Question: "Как отметить этот пейзаж?", Context: "19 октября · 15:10\nЛес и отражение гор в озере.", Hypothesis: "Галерея предлагает «Природа».", Options: categories},
		{Provider: "location", Subject: "visit-10", Kind: "visit.place", Renderer: "text", Question: "Как называлась пекарня?", Context: "Воскресенье, 20 октября · 10:30\nКупили хлеб по дороге на рынок."},
		{Provider: "diary", Subject: "show-11/person-9", Kind: "attendance", Renderer: "binary", Question: "Даня был на спектакле?", Context: "Воскресенье, 20 октября · 19:00\nВзяли билеты в театр на троих.", Hypothesis: "Один билет бронировали для Дани из книжного клуба.", Options: yesNo},
		{Provider: "gallery", Subject: "shot-12", Kind: "photo.place", Renderer: "text", Outcomes: noPlace, Question: "Как называется эта площадь?", Context: "21 октября · 14:15\nВ центре фонтан, слева ратуша."},
		{Provider: "location", Subject: "visit-13", Kind: "visit.place", Renderer: "choice", Question: "Где ты обедал?", Context: "22 октября · 13:15–14:00\nДва кафе во дворе офиса.", Options: []Option{{"cafe-55", "Сад"}, {"cafe-56", "Супница"}}},
		{Provider: "diary", Subject: "training-14/person-9", Kind: "attendance", Renderer: "binary", Question: "Даня был на тренировке?", Context: "23 октября · 18:00\nПосле работы играли в сквош.", Hypothesis: "Даня из книжного клуба спрашивал адрес.", Options: yesNo},
	}
	for _, c := range cards {
		c.ID = c.Provider + "/" + c.Subject
		c.Key = c.ID + "/v1"
		c.Schema, c.Revision = 1, 1
		c.Evidence = "demo:" + c.Subject
		if err := q.Submit(c); err != nil {
			return err
		}
	}
	return nil
}
