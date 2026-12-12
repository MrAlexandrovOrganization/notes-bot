UPDATE geo_deliveries
SET feed_published=$3, feed_publish_token='', feed_publish_after=now()+interval '5 seconds'
WHERE id=$1 AND feed_publish_token=$2 AND feed_publish_after>now()
