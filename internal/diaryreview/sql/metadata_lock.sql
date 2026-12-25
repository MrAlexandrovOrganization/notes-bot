SELECT batch FROM mobile_diary_metadata WHERE note_date=$1 AND prepared=$2 FOR UPDATE;
