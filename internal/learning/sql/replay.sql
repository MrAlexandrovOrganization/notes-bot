SELECT guid, revision, grade FROM notes_learning.reviews WHERE owner_id=$1 AND operation=$2;
