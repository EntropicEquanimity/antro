# Connect Instagram and Facebook (one-time setup)

antro posts to Instagram and Facebook Pages through Meta's official APIs. This costs nothing and needs no App Review while the Meta app only serves accounts **you** administer. Do the steps below once. Every brand repeats only steps 1 and 2 and the final Connect.

Meta renames things in its dashboard now and then. If a label differs, look for the one closest in meaning, and tell the antro project so this guide can be updated.

## 1. A Facebook Page for each brand

Instagram publishing goes through the Page the Instagram account is linked to, so each brand needs one.

1. Facebook → **Pages → Create new Page** (name it after the brand).
2. You must be an admin of the Page (the person who creates it is).

## 2. An Instagram professional account linked to that Page

1. Instagram app → **Settings → Account type and tools → Switch to professional account**. Choose **Creator** (fine for most) or **Business**. It is free and reversible.
2. Link it to the brand's Page: Instagram → **Edit profile → Page**, or Facebook Page → **Settings → Linked accounts → Instagram**.

## 3. A Meta developer app (once, for all brands)

1. Open [developers.facebook.com/apps](https://developers.facebook.com/apps/) and **Create app**. Sign in with the Facebook account that administers the Pages. Choose the app type **Business**.
2. Add the use cases:
   - **Manage messaging and content on Instagram**, and in it choose **API setup with Facebook Login** (not "Instagram Login"). Click **Add all required permissions** ([Meta's page](https://developers.facebook.com/documentation/development/create-an-app/instagram-use-case)).
   - **Manage everything on your Page** (gives `pages_manage_posts` and friends).
   - If **Facebook Login** shows up as its own product or use case, add it too.
3. Add every permission to the app. Meta shows **"Invalid Scopes: …"** at sign-in, listing each permission that is not on the app yet (antro asks for the nine below; the code's list is current). In the dashboard open **Use cases**, then:
   - **Manage messaging and content on Instagram → Customize → API setup with Facebook Login**: press **Add all required permissions** (gives `instagram_basic`, `instagram_content_publish`, `business_management`, `pages_read_engagement`, `pages_show_list`). Then **Permissions and features** in its left menu: add `instagram_manage_insights`.
   - **Manage everything on your Page → Customize**: press **Add** next to `pages_manage_posts`, `pages_read_user_content` and `read_insights` (and `pages_show_list`, `pages_read_engagement` if not there yet).
   - Developer-mode apps can use all of these on your own accounts without App Review. Permissions a use case requires cannot be removed.
4. In **App settings → Basic**: type `localhost` into **App Domains**, then press **Add platform → Website** and set **Site URL** to `http://localhost:7373/`. Save changes. Without this Meta shows "Can't load URL: The domain of this URL isn't included in the app's domains". (This is the fix for that error; it needs antro v0.3.2 or newer, which sends `localhost` instead of `127.0.0.1`.)
5. In **Facebook Login → Settings**, do **not** add a redirect address for antro. While the app is in **Development** mode Meta allows `http://localhost` automatically (its dashboard even refuses to add it: "automatically allowed while in development mode only"). Remove any `127.0.0.1` entry you added: Meta's "Enforce HTTPS" rejects plain `http` for it, which shows "Facebook has detected that antro isn't using a secure connection". Leave **Enforce HTTPS** on. antro sends Meta the `http://localhost:7373/oauth/meta/callback` address itself and returns you to `http://127.0.0.1:7373` afterwards.
   - **Keep the app in Development mode.** Once it is switched to **Live**, `localhost` is no longer allowed and sign-in would need an HTTPS redirect (a hosted HTTPS relay page forwarding the code to the local antro; not built). Your own accounts do not need Live mode.
6. Keep the app in **Development** mode. You are its admin, so you can publish to your own accounts without App Review. (Publishing the app is only needed to serve other people's accounts.)

## 4. Give antro the app's ID and secret

1. In the app: **App settings → Basic**. Copy **App ID** and **App secret**.
2. Make a JSON text:

   ```json
   {"app_id": "1234567890", "app_secret": "0123abcd…"}
   ```

3. Either paste it in antro (**Accounts → Meta app → Save**), or save it as `%APPDATA%\antro\meta-app.json` and restart antro. antro stores it encrypted.

## 5. Connect each brand

1. In antro, **Accounts**, press **Connect Instagram** (or **Connect Facebook Page**) on the brand. One sign-in connects both.
2. In Meta's window, continue as yourself and, when asked which Pages and Instagram accounts to give access, **select only that brand's Page and its Instagram account**. antro puts everything the sign-in grants into the brand you pressed Connect on.
3. Back in antro you should see the Facebook Page and the Instagram account under the brand. Repeat for the next brand.

If Instagram does not appear, the account is probably not professional or not linked to the Page (steps 1 and 2).

## What to expect

| | Instagram | Facebook Page |
|---|---|---|
| Release later | antro releases it. **The PC must be on** from about 30 minutes before the release time. | Facebook releases it (10 minutes to 6 months ahead). The PC can be off. |
| Videos | Always published as Reels. | Page video (long) or Page Reel (short). |
| Carousels | 2 to 10 **JPEG** images or clips; one image posts as a single image. | Photo post with up to 10 images. |
| Limits | About 100 API posts per 24 hours (antro reads Instagram's own counter). | 30 Reels per 24 hours. |
| Sign-in lifetime | Page tokens do not expire while you stay a Page admin and the app stays installed. antro marks the account "Needs reconnect" if Meta revokes it. | same |

Instagram can only fetch images from a public address, so antro places each carousel image on the linked Page as an unpublished photo, lets Instagram fetch it, and deletes it afterwards. Nothing appears on the Page.

## Things worth checking on the first real post

These come from Meta's documentation and could not be tested without your accounts, so confirm them with a throwaway post on each account:

1. Development mode allows publishing to your own accounts without App Review.
2. Meta accepts the automatic `http://localhost` redirect for a Development-mode app (per Meta's Enforce HTTPS notice and its dashboard message; sign-in not yet run live).
3. A Facebook Reel can be scheduled (`video_state=SCHEDULED`). If Facebook refuses, post Reels without a release time.
4. The unpublished-photo route for Instagram images works (carousel test).
5. The Graph API version in use (`v23.0`) is still supported.
