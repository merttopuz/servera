<?php
$db = new PDO(getenv('DB_CONNECTION'), getenv('DB_USER'), getenv('DB_PASS'));
echo 'ok';
