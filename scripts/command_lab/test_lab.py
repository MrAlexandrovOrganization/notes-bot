import unittest

from lab import fast, validate


class DraftTests(unittest.TestCase):
    def test_tomorrow(self):
        self.assertEqual(
            fast("Создай задачу на завтра купить хлеб", ("create_task", 0.9, 0.1)),
            {
                "action": "create_task",
                "title": "купить хлеб",
                "day": "tomorrow",
                "time": "",
            },
        )

    def test_reminder(self):
        for clock in ["", " в 29:70", " в 9:30"]:
            draft = fast(
                "Напомни завтра" + clock + " забрать заказ",
                ("create_reminder", 0.9, 0.1),
            )
            self.assertEqual(
                draft and draft["time"], "09:30" if clock == " в 9:30" else None
            )

    def test_abstain(self):
        for text, margin in [
            ("Не закрывай задачу про молоко", 0.4),
            ("Закрой задачу про молоко", 0.01),
            ("Закрой задачу про молоко и создай задачу купить сыр", 0.4),
        ]:
            self.assertIsNone(fast(text, ("complete_task", 0.9, margin)))

    def test_schema(self):
        for action in ["delete_task", "unknown", "create_task"]:
            draft = {"action": action, "title": "текст", "day": "today", "time": ""}
            if action == "create_task":
                draft["id"] = 1
            self.assertIsNone(validate(draft))

    def test_bad_time(self):
        for clock in ["00:00$", "24:00", "12:60"]:
            self.assertIsNone(
                validate(
                    {
                        "action": "create_task",
                        "title": "сыр",
                        "day": "today",
                        "time": clock,
                    }
                )
            )
