SELECT EXISTS(SELECT 1 FROM voice_retry_requests WHERE web=$1 AND job_id=$2 AND retry_id=$3);
