# 46. Backups over SFTP

**restic gets its connection from our own program instead of `ssh`** (`sftp.command`). `ssh` would need keys, passwords and settings in files and a home folder. The helper runs in the same sealed unit as restic, reads secrets only from the environment and speaks nothing but the SFTP subsystem.

**The key of the server is pinned.** The panel asks for it once, a person confirms the fingerprint, and it is stored with the target. A different key ends the connection before any sign-in. There is no "accept anyway": add the target again after a real change.

**A password or an own key.** Without a password the panel makes an Ed25519 key for this target and shows its public half once more after adding. Keys are never shared between targets.

**The address is judged when the connection is made**, because a name can lead anywhere: this server itself and cloud metadata are refused. Private networks are allowed for a NAS.

**No ZIP files**, as with a REST server: that would need a second client for writing files.
