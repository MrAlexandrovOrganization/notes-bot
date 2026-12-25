UPDATE mobile_diary_metadata SET applied=$2, prepared=''
 WHERE note_date=$1 AND prepared=$2;
