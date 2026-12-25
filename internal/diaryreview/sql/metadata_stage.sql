UPDATE mobile_diary_metadata SET applied=$4, prepared=$5
 WHERE note_date=$1 AND applied=$2 AND prepared=$3;
