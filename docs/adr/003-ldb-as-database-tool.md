# 3. LDB as the database web tool
LDB replaces phpMyAdmin and Adminer. It runs as its own user on its own origin (port 844), so a flaw in it can't use the panel's session. The
panel signs people in with a one-time encrypted token, valid for a minute, for a database user that can reach only one database.
