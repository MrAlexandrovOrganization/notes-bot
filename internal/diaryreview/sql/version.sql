SELECT (SELECT coalesce(max(version), 0) FROM mobile_diary_review_migrations),
       (SELECT coalesce(max(version), 0) FROM mobile_diary_review_daily_migrations);
