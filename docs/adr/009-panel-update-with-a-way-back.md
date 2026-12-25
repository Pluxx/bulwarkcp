# 9. The panel updates itself through apt and can go back
A unit of its own installs the new package, checks the API, the agent and a job of the worker within 60 seconds, and installs the kept old
package when one of them fails. It runs a copy of the old program, because the new one may be the broken part, and it keeps its step on disk,
so a kill or a power cut doesn't end it halfway. The database is put back only when the new version has changed the schema; what was
entered during those minutes is lost then. Alternatives: a release index of our own (a second format to sign and check), `apt upgrade` with a
hook (no way back when the package itself fails). For a security
release the web interface and the worker get a second try when the root agent works, because a site can overload the server to get rid of it;
after that the panel goes back and raises a critical alert. Limits: packages that the new version pulls in stay after going back, and an update is
refused when neither the repository nor the server has the package of the installed version. An index that nobody signs again for 14 days
stops all updates, which is the price for noticing a mirror that holds them back.
