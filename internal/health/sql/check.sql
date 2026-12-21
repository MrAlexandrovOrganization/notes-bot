SELECT EXISTS (SELECT FROM public.health_migrations WHERE version=1)
AND current_database()='notes_health' AND current_user=$1;
