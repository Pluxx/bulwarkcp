# Trials for cloud drives (ADR 048)

They answer five questions that no documentation answers. Use accounts with nothing private in them. ID, secret and tokens stay in `~/.config/bulwarkcp-trials` on this computer (readable only for you), never in the project.
The script loads rclone from rclone.org and checks its checksum. Plan about 30 minutes, most of it for the two apps.

## Google
1. Make a new Google account, or take one that is empty. Stay signed in with it in one browser window for all steps.
2. In [Google Cloud](https://console.cloud.google.com/projectcreate) create a project, for example "panel-trial". Not a project that a backup target uses.
3. Switch on the [Google Drive API](https://console.cloud.google.com/apis/library/drive.googleapis.com) for it.
4. Open the page for [Personal mode](https://console.cloud.google.com/auth/overview/personal) and choose the type "Desktop app". Copy the client ID and the secret; the secret is shown once.
   - **Personal mode doesn't work or has no "Desktop app"?** That is one of the answers we look for. Then choose "External" under [Audience](https://console.cloud.google.com/auth/audience), publish the app, and create a client of the type "Desktop app" under [Clients](https://console.cloud.google.com/auth/clients). Google then warns about an app that wasn't checked: "Advanced", then continue.
5. In [Google Drive](https://drive.google.com) make a folder `Panel trial`. Upload a small text file `by-hand.txt` into it and create an empty Google document there.
6. In a terminal: `test/cloud/drives connect google`. Allow both kinds of access, and leave both boxes ticked. Answer the question about a shared drive with no.

## Microsoft
**An app needs an Azure account with a subscription**, and a new one asks for a phone number and a credit card. If you or your company have Azure already, register the app there. The throwaway account only signs in and needs no Azure.
No Azure at hand? Then skip Microsoft for now: Google alone answers most of the questions.

1. Make a free account at [outlook.com](https://outlook.com) and open [OneDrive](https://onedrive.live.com) once with it.
2. With the Azure account: [App registrations](https://portal.azure.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade), "New registration". Account types: any Entra ID tenant and personal Microsoft accounts. Redirect address: platform "Web", `http://localhost:53682/`.
3. Copy the "Application (client) ID". Under "Certificates & secrets" create a client secret that ends soon, and copy its value, not its ID.
4. In the OneDrive of the throwaway account make a folder `Panel trial` with a small text file `by-hand.txt`.
5. In a terminal, twice with the same ID and secret: `test/cloud/drives connect onedrive`, then `test/cloud/drives connect onedrive-read`. Sign in with the throwaway account and choose the personal OneDrive when asked.
   If the second one fails, that is an answer, too: note the message.

## Run
`test/cloud/drives run` takes about a minute. It writes only into `Panel trial` and removes its own files. The output holds no secret and can go into the chat.

## Afterwards
1. `test/cloud/drives forget` deletes tokens and secrets here.
2. Remove the access in the accounts: [Google](https://myaccount.google.com/connections), [Microsoft](https://account.live.com/consent/Manage).
3. Delete the project at Google and the app at Microsoft.

## Not covered
The time for starting the sealed unit comes on top of the times for a list; it is measured in the VM. Work accounts of Microsoft aren't tried.
