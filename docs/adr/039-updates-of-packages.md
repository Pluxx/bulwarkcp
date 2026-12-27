# 39. Updates of Composer packages, plugins of WordPress and their known holes

**Composer.** "Update" does what `composer update` does, but never on the live packages.
- **In a copy.** Composer works on a copy of `vendor` and the project's own files in `.bcp-composer` on the same disk, without the project's scripts. Then `vendor` and `composer.lock` are exchanged by renaming. Only then
  run the scripts, because they need the real folder.
- **One way back.** Whatever fails or is killed, the agent puts the old packages back. The job opens a page before and after; if it only fails after, it goes back too. If the server dies in between, the next update
  starts by going back, unless somebody changed the packages since.
- **Going back** runs the scripts of the project once more, because they also publish files such as assets. The page is opened again afterwards, and the job says if it still fails.
- **Not undone:** what a script of the project did to the database or to other files. That is what the backup before is for.
- **Refused:** projects whose installers put packages outside of `vendor` (Drupal, TYPO3 up to 11, Bedrock), because they lie among the site's own files. Also sites deployed from Git, where the next deploy would bring
  the old packages back. Looking is always possible.
- **Locked code** stays locked for the website, but not for this job: Composer and the scripts of the project may write the whole app folder. A website that was taken over could leave code in its writable
  folders for them. So the compiled caches (`var/cache`, `bootstrap/cache`) are deleted as files before the scripts run, and the panel's own commands for the caches run in a unit that may write only what the website may.
  **What remains:** code that is written there again while the scripts run starts with the rights of the job. So does TYPO3's `config/system/additional.php` if `config` is writable, and that in every update, because TYPO3's
  plugin for Composer starts TYPO3 to publish its assets. The same is true for cron jobs of such a site.
- After an update only documented commands clear caches: `cache:clear` of Symfony and `cache:flush` of TYPO3.

**Plugins and themes of WordPress.** WordPress itself lists, switches and deletes them, as the site user. A name counts only if WordPress lists it; no path is built from it.
- The list loads neither plugins nor the theme (`WP_INSTALLING`). Switching off and deleting try it with plugins first, so that they can tidy up, and then without: a plugin that crashes WordPress can still be removed.
- The list can't write to the site. Switching and deleting must, so with locked code they start the code of WordPress with more rights than the website has, like its updates do.
- A plugin that breaks the start page is switched off again. Must-use plugins aren't shown. With several sites in one WordPress nothing is deleted.

**Known holes in WordPress** come from Wordfence Intelligence, with a free key of the administrator. Off until then.
- **The whole list is downloaded** (over 100 MB), so Wordfence learns the key and the address of the server, but nothing about sites. It is read entry by entry and only matches are kept: a made-up list of
  100 MB needs about 3 MB of memory. When nothing is installed that wasn't there before, the panel only asks whether the list has changed.
- Once a day at most, and not before the time that Wordfence names after "too many requests".
- Versions are compared as PHP's `version_compare` does. An extension without a version counts as affected.
- **Copyright:** the notices and licenses that the shown entries carry are stored and shown with them, as plain text, and each hole links to its entry.
