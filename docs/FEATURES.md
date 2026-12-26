# Dux Music features

The full list of what Dux Music does. The [README](../README.md) has the short version, installation and the online services it contacts.

## First-run setup

- Shown while no library exists, in steps: Libraries (Next waits for the first one), Online (YouTube Music in search, similar artists and the listening history, a switch each), Interface (the player look, the navigation's pages and entries and Home's shelves, with a miniature of the app and a button to add more; it starts with Home, Library, Favorites and the library entries, and Home's usual shelves), Appearance (style, system, light or dark mode, palette, cover color and title bars), Optional dependencies with what is installed and its version, and Playback (volume, equalizer, crossfade and pausing when the output disconnects).
- Finish opens the welcome page: Start playing queues the whole library shuffled and stays paused, and Open advanced settings opens Settings. Its covers come from the library, or from YouTube Music's suggestions when that is the only library.

## Libraries

- Local libraries (several folders in one library, indexed and watched; Include subfolders on the library page covers all of them, and a changed folder list or switch rescans by itself) and any number of server libraries. Jellyfin also signs in with Quick Connect, so no password is stored.
- A folder is added by path or with Browse. Adding a library refuses a folder that doesn't exist or is already in a library, and a server account that is already added. A server address without `https://` or `http://` is tried with both, and a server that can't be reached during a sync shows Server unreachable with Try again.
- Files without an ALBUMARTIST tag are grouped by album title within their folder: one artist on every track is the album's artist, a lead artist with guests ("feat.", "&") keeps the album under the lead, and mixed artists or a COMPILATION tag make it a Various Artists album. Files without an ALBUM tag form an album named after their folder. Favorites, ratings and plays follow a regrouped album.
- Genres are merged across case and accents ("Rock" and "rock" are one genre) and split on ";" and on several GENRE tags. "/" is kept, as in R&B/Soul.
- Server catalogs are kept on the device once a first sync finishes: browsing and search are instant and work while the server is unreachable, where tracks without a cached copy show that they can't play. The catalog is checked every 15 minutes, read in full when the server reports a change (at most hourly), at least daily, and on Rescan. The sync waits on a metered connection unless started by hand. A sync by itself keeps what it has when the server lists under half of the tracks. Sync now asks first when the server lists no tracks, under half of them or under half of the favorites, says how many tracks and favorites it would remove (and that cached tracks of those favorites go too, when there are any), and removes nothing until confirmed. A confirmation covers only what it named: if the server lists less by then, it asks again.
- Album track lists show each track's artist. Server tracks show a cloud only while their server is down.
- A server library's page has a Connection row for servers that need more: a second address used when the first one can't be reached (https, except for this computer), a client certificate (`.p12` or `.pfx`) and extra request headers, kept in the keyring. A second address has to be the same server and account. A server with a certificate nobody signed is offered with its fingerprint to accept, and a changed certificate is refused until accepted again. With any of these, tracks are fed to the player through the app, and a server with its own certificate, a client certificate or headers can't be cast from.
- Sync play queue on an (Open)Subsonic library's page (on by default) keeps that server's tracks of the queue and the position on the server, also those from mixed queues. When another device left a different queue there, the Continue card on Home offers it with a Continue button; nothing changes until it is pressed. `dmusic queue take` does the same. Jellyfin keeps no play queue.
- A library has its own page whose sections the pen button in its header shows or hides (Playlists and Favorites start hidden). Pin it as a navigation entry in Settings > Pages.

## YouTube Music

- Add library offers a card per kind. An Add pages step after adding YouTube Music offers its pages for the navigation.
- Sign in to YouTube Music, the first option of the Log in step, opens the default browser (another installed one when the default isn't supported) with a temporary profile of the app's own. The session made there is the app's alone, so logging out in the everyday browser leaves it signed in. Browser extensions, such as password managers, aren't in that window. The app takes the session by itself once signed in and deletes the profile when the window is closed, which should happen without logging out. Firefox, Zen, LibreWolf, Floorp, Waterfox, Chromium, Chrome, Brave, Edge, Vivaldi and Opera work.
- Share a browser's login copies the session of a signed-in browser profile (Firefox-family or Chromium-family, Opera included, from the distribution or Flathub, Firefox also as a Snap). Logging out there also signs the app out. When YouTube no longer accepts the login, it is taken again from the same profile by itself.
- Paste cookies takes a Cookie header or cookies.txt, with a short guide to copying them from the browser.
- The saved songs, likes, albums, artists and playlists sync like a server library. Sync favorites on the library's settings page keeps the app's likes and the account's likes in step.
- Home gets three shelves (Mixes for you, Discover, New from followed artists), with one Set up card in their place until a YouTube Music library exists. A shelf's title opens a page with everything the service offers, and followed artists take turns on their shelf.
- While the app's background service runs, each followed artist is checked for new releases about once a day, one at a time and not on a metered connection. Artists far behind are caught up at up to 20 an hour, and what came out during a break of more than a month isn't marked as new. The `checkNewReleases` setting turns this off.
- Search also asks YouTube Music for songs, albums, artists and playlists outside the library. The app search shows the best match first, then the groups by how well they fit. The service's results are groups of their own after the library's of the same kind, or before them when they fit clearly better, and its playlists come last. Their titles open the service's full search page with type chips.
- The Artists page leads with a Subscriptions section while a library with an account has subscriptions and Sync favorites is on: the followed artists, also those without an album in the library. Its title opens them all, and the page's edit mode can hide it. Filtering the page puts it aside.
- Artist pages are live: subscriber count and plays on top songs (shown with an English system language only), Subscribe, All songs, and Albums and Singles sorted Newest first or Popular.
- Start radio and Explore (trending songs, new releases, music videos, moods and genres from the account) come from the same service. The Albums list holds saved albums.
- The library's page is fixed, with no pen button. A Your library row of buttons with counts opens Favorites (likes or local favorites, as Sync favorites says), Albums, Playlists and Artists, each only when it holds something. The Artists list shows the followed artists, and its All filter adds the library's others; the button counts the followed ones. In the navigation it is called YT Music unless renamed. Below come Mixed for you, New from artists you follow, New releases, Trending, Discover mix and Moods and genres. A title opens the full list, and a chip opens that mood or genre in Explore. Without an account the page shows a Log in card, New releases, Trending and Moods and genres.
- Likes and edits to own playlists go to the account, tracks stream through a local proxy, and cache rules keep copies.
- Sharing, in the ⋮ menu of an own playlist, sets who can see it (Private, Unlisted or Public) and creates, copies or withdraws a link that lets others add tracks. A link makes a private playlist unlisted and leaves a public one public. The link is not stored, so it can only be copied while the dialog is open.
- When the session holds several Google accounts or a brand account, the Log in step and the library's settings page list them with their photo and email (the handle when there is no email). Picking one switches the library to it: songs, likes, playlists, Home shelves and mixes of the old account leave, likes not yet sent to it are dropped, and hearts kept in the app with Sync favorites off stay, and so do tracks in the queue and the cache. A new sign-in to several accounts asks for a choice before Add or Save is enabled; with one account it asks nothing. Signing in again keeps the account the library acts as.
- The Log in step also offers Without account: search, artist, album and playlist pages, Start radio, Explore and playback work, and hearts stay in the app. The saved library with its sync, own playlists, the three Home shelves, Subscribe and Sync favorites wait for a login, which the library's settings page and the Home card offer later. The same library then syncs and keeps its hearts.
- Hide known AI songs (on by default, in the library's settings page, in setup and when the library is added) leaves out what the service suggests or finds. It uses YouTube's AI labels and the public [AiSList](https://github.com/Override92/AiSList) blocklist:
  - Tracks YouTube Music labels as AI-generated, and artists on the blocklist with their tracks and albums.
  - An artist whose checked songs are clearly labelled (at least three, and no more than one clean song in ten) counts as AI as well, with its songs and albums. Only the primary artist counts, not featured guests, and a few labelled songs among clean ones don't hide a human artist. The verdict flips back when clean songs come in or after three weeks. An album whose checked songs, at least two, are all labelled is hidden too.
  - Where: search, Home shelves, the library page, Explore and its categories, artist pages, similar artists, Start radio, similar tracks and the autoplay picks.
  - Never hidden: saved songs, likes, songs in a playlist (also where search, radio or autoplay suggest them), history, the queue, an album or playlist opened directly, and the page of an artist you opened. A playlist of the account counts once it has been opened or read since the app started. Cache and download rules, and albums or artists added by hand, read an artist's whole list.
  - Checked before they are shown, so a labeled track never appears and then vanishes: search results (all songs of the answer count as evidence for the artist and albums in it, before the artist, albums and songs are cut), the first dozen tracks of a shelf, every track of a "See all" page, an artist's top songs and the picks of autoplay. A radio waits once for all its pages. A search is checked first.
  - Checked in the background, for the next list: the rest of a long shelf and the next page of a track search.
  - A check that isn't back within about one second is skipped: the track is shown and stays shown, and its answer applies from the next list on. The same goes for a service that is slow, rate-limited or offline: nothing waits for it. An artist the checks can't decide yet is shown.
  - Turning it off or on changes the open search, artist pages and the other pages that ask again, without a restart. The `libraries setOptions` command takes `hideAI`.
  - Answers are kept on disk, the list is downloaded in the background and refreshed daily (not on a metered connection).
- With Hide known AI songs off, a small AI badge marks the YouTube Music songs and artists known as AI (list, label or learned artist): in song rows, tiles, the top search result and the artist page. A badge asks the daemon about what is shown only (`catalog.aiMarks`), known verdicts come at once, the others as a `catalog.ai` event once checked in the background, and the badge fades in without moving anything. Nothing waits for it.
- An age-restricted track plays through yt-dlp with the library's session, which needs Deno. yt-dlp acts as the session's first account, whichever account the library uses. The cache and downloads get one such track a minute at most, and playback goes first. A track that fails twice is left alone until it is cached or downloaded by hand or the library gets a new login, and so is every such track when YouTube hasn't confirmed the account's age.
- When YouTube refuses the connection (a bot check or a rate limit, common on a VPN), the app says so and stops asking for a while: no caching, no downloads, no lookups ahead. With a login, yt-dlp and Deno the playing track and the one after it go through yt-dlp with the session meanwhile. The cache and downloads wait, show why in Settings > Downloads, and go on by themselves when the wait is over, the network changes or a new track starts to play.
- A queue with several libraries plays on with the others while one's service refuses streams, limits requests or can't be reached, and says so once. It also passes over an age-restricted track that can't play. A track picked by hand is tried all the same and shows its failure.
- Playback goes on after a change of network, such as a VPN turned off, without a restart.
- Only one YouTube Music library can be added.

## Cache and downloads

- The cache (Settings > Downloads) holds copies of server and YouTube Music tracks in the app for offline playback. The icon button on an album, playlist or artist page adds it, and its tooltip tells how far it is. Rules for favorites, recently or most played tracks and everything cover all servers or one, and rules for an album, artist or playlist cover that one. There is a size limit. The next three songs of the queue are cached ahead, one at a time. The playing song's copy is made from what mpv has loaded of it, without another download and on metered connections too. Where that isn't possible (the built-in player, a part skipped before it loaded, a very large file) it is fetched once. On a metered connection nothing is cached ahead and rules wait, unless Cache on metered connections is on; single songs added from their menu are cached anyway. The playing and the next songs keep their copies when a rule or the size limit makes room, and go once they are past. When a server suddenly lists nothing for a rule, or favorites or everything shrink to less than half (more than ten tracks gone at once), the copies stay for a day before they go. Copies go at once after a heart is taken off, a library is cleared or tracks are removed from a server playlist in the app.
- A new install starts with one cache rule, for recently played songs of all servers with their lyrics, up to 10 GB. While a recently played rule covers a library, songs cached ahead stay too, played or not. The rule can be changed or removed like any other.
- Favorites and ratings set while a server is unreachable are sent once it is back.
- The track menu has Rate… (stars; for libraries that store ratings) and Show in folder (local files, selected in the file manager where it supports that). A menu saved before they existed adds them in Settings > Pages.
- Each server library's cached tracks are listed in Downloads, where a track can be deleted, or deleted and excluded so no rule caches it again until Cache again.
- A single song is added to the cache from its menu. A cached track has a mark in track rows. `dmusic keep library:id…` and `dmusic unkeep library:id…` do the same from the CLI.
- Download to folder writes tracks as files into a folder: the original files of a server, or tagged Opus or AAC with the cover for YouTube Music (with or without an account), as `Artist/Album/NN Title`. It lives in the ⋮ menu of an album, playlist, artist or track, which shows its progress, Stop downloading and Open folder. Settings > Downloads sets the download location: a folder picked every time, or always the same folder (the downloads folder to begin with). A rule for favorites, a playlist, an album, an artist or a whole library downloads what is there now and what a later sync brings, into a folder of its own. A one-time download that has to wait survives a restart. Rules wait while the connection is metered. Track number, album artist and year missing from a search or playlist come from the album. A file is complete before it gets its name, so a music server can watch the folder, and downloading pauses while the folder is missing, full or read-only. Tracks that can't be fetched, such as age-restricted ones without an account, are left out, and the track's menu says why.

## Playback

- Gapless playback, crossfade, volume normalization, skipping leading and trailing silence, an equalizer and several outputs at once.
- With volume normalization on and ffmpeg installed, a server or YouTube Music song that has no loudness value yet starts at the typical level of its library and, once measured, eases to its own at about 1 dB a second.
- Stop after a chosen queue entry. Shuffle mixes the tracks of a list of tracks (a playlist, favorites, the tracks page, history, one album on its own, Shuffle all) and orders the albums of a list of albums (an Albums list or shelf, a genre's or library's albums) while each album stays in track order. It holds for the shuffle buttons, the shuffle switch on a running queue, a restored queue and `dmusic shuffle`. An artist's page shuffles tracks.
- When the queue ends it continues with similar tracks by default, or random ones, or stops (Settings, Playback). 5 tracks at a time. Similar picks by the artists, genres and playlists of the whole session and the server's similar tracks.
- Clear queue, in the queue's ⋮ menu, removes everything but the current track, which plays on, and stops the queue from continuing. The setting stays, and the next queue follows it again. Undo brings back the tracks and the continuing.
- The queue marks tracks you added and tracks it added by itself. Play next lines tracks up in the order you add them.
- Save the queue as a new local playlist from the queue menu (Add to playlist…), or with `dmusic queue save <name>`.
- Local playlists mix tracks from any library, next to the servers' own playlists. Add a track to several at once and see which ones hold it. While a playlist is sorted by its own order (with no search), the track number moves the row by drag, or with Ctrl+Up and Ctrl+Down; a server playlist saves the move to the server. A server playlist that changed elsewhere refuses a move or removal and is loaded again. Undo after a removal brings the tracks back, at the end of the playlist when their old place is unclear. Select in a track's right-click or ⋮ menu (or Ctrl/Shift-click) turns the numbers into checkboxes; Escape turns them back.
- Adding a track a playlist already has asks first: Skip it, or Add anyway. `dmusic ipc localPlaylists.add` and `playlists.update` refuse such an add unless `duplicates=add` or `duplicates=skip` says what to do.
- Listening history is kept without limit and stays on this device. Recorded: every listen of a second or more, skipped ones too (when and in what time zone, how long, how it began and ended, what it was played from and on which Home shelf or page), why autoplay chose a track, favorites and ratings set in the app, tracks added to or removed from a playlist by hand, which suggestions on Home, Explore, library pages and artist pages were shown, opened, played, hidden or passed over, autoplay picks that were removed or skipped at once, and when a followed artist's release first showed up. The history, play counts and statistics show the listens that count (half the track or 4 minutes). Delete local data on the Statistics page deletes all of it; favorites, ratings and the servers' own play counts stay.
- Suggestions of the app's own for Home, worked out on this device from the listening history (IPC method `recs.home`): tracks like one that was liked, artists hardly heard so far, new releases of followed artists, forgotten favorites, what was begun, what suits the time of day and a list for the week. They stay the same for a day. Which artists they lean towards follows what is played, followed artists, liked and favorite songs (once per song) and, a little, the songs the libraries hold. A name spelled with another hyphen or apostrophe is the same artist, in the statistics too. An artist takes at most two places, and one ignored for days steps back for a while. Services are asked for new music at most 25 times a day, never on a metered connection. Autoplay prefers what is liked and avoids what was skipped lately.
- Keeps playing with the window closed, with MPRIS and a tray icon.
- Prevent suspend while playing (Settings > Playback, off by default) keeps the computer awake while music plays here, or while this computer feeds a Chromecast; the screen can still turn off. It uses logind (the desktop portal in Flatpak) and is hidden without either.
- Start at login (Settings > General, off by default) starts the daemon without a window, through an entry in `~/.config/autostart` (the Background portal in Flatpak). Turning it off removes that entry and nothing else.
- Fade on pause (Settings > Playback, off by default) fades out before pausing and in after resuming, in a quarter of a second.
- The sleep timer fades out over its last minute, with either player; the saved volume stays. A cast device is not faded.
- A proxy for everything the player fetches from the internet (Settings > General): `http://`, `https://` or `socks5://`, with the password in the keyring. Empty keeps the usual environment variables. It covers servers, YouTube Music, lyrics, artist info, scrobbling, mpv's streams and yt-dlp; the home network is reached directly unless that switch is off, and `NO_PROXY` still applies. Casting devices and the sign-in browser window use their own network settings.
- MPRIS shows the playback speed as Rate and sets it from 0.5 to 2 when the player can change speed (mpv). The speed set there is saved like the one in the app.
- Phones can control the player over the network through KDE Connect or GSConnect (through MPRIS), until a LAN remote exists.
- Casting to a Chromecast through [dux-cast](https://github.com/Conava/dux-cast).
- Scrobbling to ListenBrainz, Last.fm and the server. Each library turns either off on its own.
- Send hearts to ListenBrainz (Settings > Scrobbling, off by default): a heart set or removed on a track in the app is sent as feedback, in order and retried like scrobbles. ListenBrainz files it under the MusicBrainz recording, so a track it can't match is skipped. Imports and syncs send nothing.

### Without mpv

mpv 0.38 or newer is recommended. Without it a built-in player plays FLAC, MP3, Ogg Vorbis, Opus, WAV, AIFF, AAC (M4A, M4B, MP4, raw ADTS) and WebM or MKA with Opus through PulseAudio or PipeWire (pipewire-pulse), but not ALAC, WavPack, APE or Musepack files. It has no crossfade, speed control, equalizer or several outputs at once, and can't seek in a track the server converts while it plays.

## Lyrics

- Optional synced lyrics with word or syllable fill, in the full view and as one line in the bar, on by default.
- Where two singers overlap, every line still being sung stays lit and in view until it ends. The lyrics only scroll down while a song plays.
- Lyrics stored inside local music files are used: the ID3 lyrics and synchronised lyrics frames, the `LYRICS`, `UNSYNCEDLYRICS` and `SYNCEDLYRICS` tags and MP4 lyrics, plain or timed, also timed as LRC inside a plain tag. A lyrics file beside the track goes first, then the file's own lyrics, then the online providers, so plain lyrics in a file also go before timed online ones; the lyrics menu switches to those. They are read when a track's lyrics are asked for, without a library rescan.
- Latin letters (Settings > Lyrics or the lyrics menu, off by default) puts a reading below each line in Korean (Revised Romanization), Mandarin Chinese (pinyin with tones), Cyrillic (Russian, Ukrainian, Belarusian, Serbian, Bulgarian) and Greek. It is worked out on this device; words stay timed in the original line. Chinese takes a character's most common reading outside a short list of words, so some polyphones come out wrong. Japanese, Cantonese, and scripts that leave out vowels or spaces, such as Arabic, Hebrew or Thai, get none.
- A choice of source. Automatic says which source it uses, how that is synced and what was done to match it to the audio. A source picked by hand plays exactly as it was sent, and says only whether it is synced by syllable, word or line, or not at all.
- Timing is matched to the singing in tracks with a copy on this device, across the whole song, so a source that starts early or drifts still lands on the words. Lyrics only move when the song asks for it. The next track in the queue is matched before it plays, and a track matched once shows that timing from its start on every later play, also offline. When the match isn't sure, a source shows with its own timing, one that reports the track's length before others.
- Lyrics of another version of the song, such as a live recording or an edit, show as plain text unless both halves of them match the track's audio. A recording that fades early gets the lyrics up to its end.
- A timing offset per song of up to ±20 s that holds for the lyrics it was set against. `dmusic lyrics offset 2` sets it, `+0.5` or `-0.5` moves it (a signed number always moves it).
- When a track has no lyrics, the full view says so where the lyrics would be.
- Karaoke: the microphone button in the full view's header fills the window with the lyrics in large text, with the track, the seekbar, previous, play and next, and the next track. The previous, the current and the next line are the same size, with the one after them smaller below; the current one is told by its color. A line keeps its size and color until all of it has been sung, and each new line moves the text up by one. Words fill as they are sung; lines without word timing fade in on their cue. The close button or Escape returns to the full view. Needs synced lyrics; without them the button is off and says why.
- In a duet each voice has its side, its color and its own previous, current and next lines, which move only with that voice. Lines sung together sit in the middle and hold both sides. A steady background light follows the singer and stays through the gaps.

## Search

- Search ignores case and accents ("bjork" finds Björk), finds each word in any field ("daft lose" finds "Lose Yourself Tonight" by Daft Robots) and ranks exact, then starting, then contained matches first, titles above albums and artists.
- App search groups its results with a Top result first and Settings last. A group opens as its own page, and the arrow keys and Enter move through the results.
- While typing, the search field suggests names from the libraries at once and, after a short pause, what YouTube Music suggests for the text (asked without the session, and not while online search is off).
- The empty field lists the last 20 searches, kept on the device. The × button or Delete on a highlighted one removes it, and Clear recent searches removes all. With the listening history off, none are saved or shown; Delete local data removes them too.
- The arrows move through the list, Enter picks, and Escape closes it.
- Settings are searchable.

### Web links

- A YouTube or YouTube Music link to a song, album, playlist or artist pasted into the search field is offered as that item: Enter plays the song or opens the page. It needs a YouTube Music library, with or without an account.
- `dmusic open <link>` does the same from a script or another program: a song plays, anything else opens in the window. With `--play` or `--queue` it plays or queues the item without opening the window.
- Copy link is in the ⋮ and right-click menus of a YouTube Music library's songs, albums, artists and playlists. `dmusic link <track|album|artist|playlist> <library id> <item id>` prints it.
- Private and missing items are reported as such. Links by handle (`youtube.com/@name`) aren't read.

## Look and layout

- The player has arrangeable elements, also in lines above and below the seekbar.
- Player look in Settings > Now playing: Floating (the default) or Card. Floating is one round pill at the bottom that fills up as the track plays. Its row is fixed: the cover, the title with its heart, then ⋮, shuffle, previous, a larger play and next at the end. When the title runs short, shuffle and then the heart move into ⋮. The ⋮ also holds repeat, go to artist and album, add to playlist, the sleep timer, playback speed, the device and details. A click outside its buttons opens the full view. Lyrics and queue beside the pages are cards.
- The window header's lyrics and queue button opens the panel on the view last shown there and closes it again. Without the header, the floating player's ⋮ has the entry instead. The Card player has its own lyrics and queue buttons, so the header button and the panel's selector show with it only when the bar lacks one of them: with nothing playing, in a narrow window or after a button was removed.
- Elements can sit Across the top of the bar, and the play button can Show label.
- The full view has two layouts. Side panel (the default) puts the player in the middle: the cover, the title and artists, the seekbar with its times, the transport, and a row with volume, the sleep timer and add to playlist on one side, lyrics and queue on the other. Bottom bar shows the cover with the track beside it, an area under it for the lyrics or the queue, and every control in a bar at the bottom, with the playback device among them; in the side panel layout the device is in the view's ⋮. In both, a click on the title opens the album.
- In Side panel the player's lyrics and queue buttons each open a panel after the player, at least as wide as the player where the window has the room. With both open, lyrics move before the player and the queue stays after it; where two don't fit, one takes the other's place. The player and the open panels are centred together.
- Seekbar in Settings > Now playing sets the seekbar of the full view and the Card player: a Slider (the default), a thin line with an upright or round handle whose played part is a wave while playing (Wavy, on by default), or a Bar, thick and without a handle. The floating player keeps its own fill. Under it the page shows live previews of the player and the full view side by side, which follow every option.
- In a narrow window every layout shows the player alone, with lyrics and queue in one bottom sheet over it. The player's lyrics and queue buttons open it, tabs switch between the two, and the handle (a click or a drag down), a click on the dimmed player or Escape closes it.
- The view reopens with what was open last. In a narrow window with Bottom bar the track goes under the cover. Long titles and artists scroll while a track plays. Its ⋮ has go to artist and album, the sleep timer, playback speed, track details and Customize. With the header it keeps the window's top bar.
- The layout and its options are in Settings > Now playing and in the view's ⋮ > Customize, which stays open while trying them: Side panel, Bottom bar (Card, controls in a raised card, or Integrated, a flush bar, as small pictures), and Ambient mode in both (the blurred cover behind the whole view, off by default).
- Pages open on the click: an album, artist or playlist shows its title and cover at once and fills in as its data arrives. Resting the pointer on an online tile or row fetches its page ahead, and recent answers are kept for Back.
- A customizable Home and track lists, and custom pages with their own columns, limit, grouping and icon.
- A Home shelf is a Carousel, Grid, List (with Auto columns it splits into columns on wide windows), Lead tile (the first item large, the rest in two rows of small tiles beside it) or, for Most played, a Ranked list (numbered, with the play count, up to two columns of five). New installs start with Recently added and Recently played as lists in columns, Most played as a ranked list and Discover as a lead tile. Home that was edited before keeps its looks; Reset on the edit page brings the defaults.
- Home shelves of the app's own suggestions, in Add shelf under Recommendations: Keep listening, More like recent plays (named after what it is similar to), Discover, New from followed artists, Forgotten favorites, one for the time of day and a weekly mix. They are put together on this device from the listening history. A shelf with too little to go by doesn't show. A card says why it is there when the shelf's title doesn't already. A new installation starts with the first four, and a Home that exists stays as it is.
- Suggest less of this artist and Hide artist in the menu of a suggestion, and Hide artist on an artist's page, both with Undo. A hidden artist is never suggested and never picked by autoplay. The library, playlists, favorites and search still show it. Settings > Online services lists the hidden artists.
- Home shelves include Speed dial (shuffle all and pinned entries), Genres (chips for the genres with the most albums) and Statistics (the last week's plays per day and the top artists; its title opens the Statistics page). A button in Home's header opens History.
- Navigation is a rail or a bar. Settings > Pages > Navigation picks the style: Automatic (a rail from 760 px wide, a bottom bar below), Rail or Bar. Bar position (Top or Bottom) is for Bar only, and Labels sets labels for rail and bar: Automatic (labels in the rail, icons only in the bars), Labels or Icons only. The expanded rail always shows labels. The bottom bar has large icons. A top bar needs title bars, so it turns them on.
- The navigation starts with Home, Favorites, Playlists, Library and, for a YouTube Music library, an entry with its logo that opens the library's page. Explore is a page you can add in Settings > Pages.
- When the entries don't fit (a bar by width, the rail by height), Tracks, Albums, Artists and Playlists fold into Library together, and Library takes the place of the first of them. Only then do labels go, and after that the row scrolls. Folding changes only what is shown, not the saved entries.
- Library holds Tracks, Albums, Artists and Playlists as tabs. New playlist and Import are on the Playlists tab. Import reads M3U and PLS files, YouTube links and Metrolist's CSV included, and a Metrolist backup: its playlists, likes, followed artists and listening history. YouTube songs need a YouTube Music library. Playlists and history are in right away; account playlists, likes and follows are added in the background, with Sync favorites on one at a time. Quitting the app's background service stops that, and importing the backup again continues it. A page opened from Library keeps Library marked.
- Every page but Home has a pen button in its header that opens Page options, a sheet with switches for the columns or info lines, the layout, the tabs or sections and Reset. Clicking a column header sorts the list, and the sort is remembered per page. On the Playlists page the sheet also turns on Collection tiles. On a custom page it also renames, duplicates and deletes the page and changes its icon. On an album or playlist page, Cover and tracks puts the cover above the tracks (Stacked) or beside them (Side by side) for every page of that kind, which needs a wider window.
- The Text element of the now-playing surfaces shows a line built from a [text template](#text-templates).
- Track list columns are resized by dragging the border between two of them.
- Every settings or setup list that adds has its Add button at the end of the section title's line (Cache automatically and Download automatically rules, Pages entries, Home shelves, a local library's folders, which also has Enter a path next to it). An empty list shows one card with centered text such as "No rules".
- Favorite tracks are numbered by date added and sorted by that number unless another sort is picked.
- Settings > Pages: Navigation (style, Bar position, Labels), the entries (drag to reorder, remove, Add at the end of the section title, Reset navigation; Home stays, and Search has its own row below with no controls), Page header (Plain or Cover tint, for album, artist and playlist pages), Buttons and menus (the row buttons, ⋮ menu and right-click menu all pages share).
- Statistics, from its Home shelf: this device's plays per local day, and top artists and genres over the last 7, 14 or 30 days (IPC method `history.stats`, `days` 1 to 366, default 7; it also answers `listened`, the seconds heard, and `skipped`, the listens left with Next or another pick before they counted). A range that fails to load goes back to the one before.
- Density sets the spacing of lists, tiles, sections and navigation. Settings > Appearance shows Light and Dark as cards with a preview. Color from the cover is off, for now playing only or for the whole app, in Settings > Appearance, and gives neutral colors for grey, black or white covers. The Opacity switch reveals Background and Foreground sliders for the window.
- Palette in Settings > Appearance and in the first-run setup: a preset theme (Dux, Catppuccin, Gruvbox, Nord, Tokyo Night, Dracula, Rosé Pine, Everforest, Solarized, One Dark, Kanagawa; the color mode picks the light or dark variant), a palette generated from one color, or a Dux Shell theme file. The colors follow Dux Shell when it is running.
- The header shows the search field on windows 760 px wide or more, with the integrated header and no top bar. Elsewhere Search is a navigation entry: in a rail it stands at the bottom above Settings, apart from the pages, and in a bar it is always the last page entry, wherever the saved order puts it. The player's place at the bottom or side is remembered across restarts.
- Settings > Online services holds everything that is recorded or sent, a switch each: the listening history and what became of suggestions (kept on this device), online lyrics, artist info, similar artists, YouTube Music in search and the check for new releases (asked of a service), scrobbling and Discord (told to a service). Use online services turns all of the online ones off at once and later brings back those that were on; the libraries still connect to their servers. An installation from before this page asks the main choices in a dialog at each start until Done is pressed.
- Settings open inline over the main window (the default) or in their own window (Settings > General > Open settings in). Inline, a back arrow and the title share the row with the window buttons, above the search. The arrow or Escape leaves them, and changing the place moves open settings over on the same page.
- Without the header (title bars off, or the Handle or Hidden layout) the settings window has a close button, and a handle to move it with the Handle layout, inline settings a back arrow above the search, and on narrow windows Back returns to the section list.
- Settings > Appearance > Title bars has a Window layout with title bars on, as in Dux Shell: Integrated (the window buttons share the header row), Handle (a thin drag handle, right-click for Maximize and Close) or Hidden (no title area: the top strip and the page headers move the window, Escape closes it). Handle and Hidden leave out the header, so Search and Settings are navigation entries as without title bars. A top bar keeps the integrated layout. With Dux Shell running and followed, its title bars and layout apply, and Custom in the Transparency card brings these rows back.
- Settings sits at the bottom of the rail and in the header with a bar. Without the header it is the bar's last entry. Quit Dux Music is the last row of Settings > General.
- Back and forward through the pages with Alt+Left and Alt+Right or the mouse side buttons. Each page returns to where you had scrolled.
- Style follows Dux Shell when it runs: animation speed, corner radius, ripple, elevation, blur and focus ring. Without it, animations last 250 ms and corners follow Hyprland's rounding, else the default.
- A settings file that is not valid JSON is kept as it is, a copy gets the suffix `.bad`, and a "Couldn't read settings" toast shows.

## Backup

- Settings > General > Backup writes one `.dmbackup` file and restores it. Logins are never in it, so servers and accounts ask to sign in again on a new machine.
- In it: settings and layout, libraries, favorites and ratings, playlists, listening history with its reactions, download rules, unsent scrobbles, hidden and "suggest less" choices, and chosen lyrics with their timing.
- Not in it: music files, downloads, covers, caches, recent searches and window rules.
- A restore lists the parts with their counts and replaces them or adds to what is there. Settings and download rules can only be replaced. The player restarts to apply it, so a restore is all or nothing, and Undo brings back what it replaced.
- Automatic backups go daily or weekly into a chosen folder when something changed, and the newest five are kept.
- `dmusic backup <file>` and `dmusic restore <file>` do the same. `--only playlists,favorites` picks parts, `--add` adds instead of replacing, `dmusic restore --undo` takes the last restore back.

## Integrations

- Optional Discord Rich Presence for the playing track, off by default, in Settings > Integrations. It has templates for its three lines, a choice of the app name or one of those lines as the status on the profile, a progress bar for tracks of known length, the album cover from MusicBrainz and the Cover Art Archive, or from the library's server when it serves covers without a sign-in, in place of the app logo (off by default) and a preview of the card.

## Flatpak

- Every file and folder chooser is the desktop's portal chooser, and the path fields next to Browse are hidden. A picked folder is listed by its real path on the host.
- Music and Downloads are open to the app. Any other folder is shared through the picker and stays available after a restart.
- Folders shared through the picker send no change events. They are checked every 10 minutes, and the library says so instead of "Changes are detected automatically". Rescan in the library's settings checks at once. Folders under Music are watched as usual.
- Sign in to YouTube Music can't start a browser from the sandbox: it shows the command to run in a terminal for a chosen browser (from the distribution or Flathub, not a Snap), which opens the sign-in window with a temporary profile in the app's own data folder. No extra permission is needed. Pasting cookies shows its guide open.
- Share a browser's login first walks through the one-time setup that lets the app read a browser's profile: choose the browser (Firefox, Zen, LibreWolf, Floorp, Waterfox, Chromium, Chrome, Brave, Edge, Vivaldi or Opera, from the distribution or Flathub), run the `flatpak override --user --filesystem=<folder>:ro io.github.conava.DuxMusic` command it shows for that browser's profile folders (or add them in Flatseal), then quit and restart Dux Music. After that sharing works as outside the sandbox. `flatpak override --user --reset io.github.conava.DuxMusic` takes the access back.
- Not available: casting to a Chromecast, Hyprland corner rounding, Dux Shell window rules and following the system volume. The settings for them are hidden.
- Dux Shell's style files are read from the host, so the style follows the shell as usual. Notifications and the color scheme go through portals.

## Command line

- `dmusic` opens the window. Every action has a command that starts the player hidden if it isn't running: `dmusic toggle`, `dmusic next`, `dmusic previous`, `dmusic seek`, `dmusic volume`, `dmusic shuffle`, `dmusic sleep` and more. `dmusic --help` lists them.
- `dmusic mute`, `dmusic repeat` and `dmusic continue` refuse an unknown argument and name the valid ones.
- `dmusic volume` takes 0 to 100 (up to 130 with Allow volume above 100% in Settings > Playback) and says when it capped a level.
- `dmusic queue` names where the queue came from and each track's library.
- `dmusic continue similar|random|off` sets how the current queue continues when it runs out, like the queue header's switch.
- `dmusic suggestions less <artist>` suggests an artist less for half a year, `hide` keeps them out of suggestions and autoplay for good. `undo`, `unhide` and `hidden` take that back and list the hidden ones. Delete local data keeps these choices, with the artists' names.
- `dmusic sleep after <number>` stops when a queue entry ends, numbered as `dmusic queue` lists it. A rule behind the current track is dropped unless repeat all is on, and while casting the receiver gets the queue only up to that entry.
- `dmusic play <folder>` skips files it can't read and says how many. `dmusic play` can return before a slow track has started.
- `dmusic restart` starts the player again from its binary, so an update or a rebuild takes over. The window reopens if it was open, playback carries on if it was playing, a paused track stays paused at its position, and a dev window keeps its tree. With nothing running it opens the window.
- `dmusic searches` lists the last searches, `dmusic searches remove <search>` and `dmusic searches clear` remove them.
- `dmusic watch` and `dmusic status --format` for status bars and scripts (see below).
- `dmusic dev pageshape <library> <page>` prints the structure of a YouTube Music page as the library's session receives it (renderer names, counts, id prefixes, what the parser takes) without any title, name or full id, so it can be shared when a page stops loading.

## Keyboard

These keys are fixed. Space, the arrows and F leave a text field or a control reached with Tab to that control.

| | |
|---|---|
| Space, Ctrl+Space | Play or pause. Ctrl+Space also works in a text field. |
| Left, Right | Seek back or forward 5 seconds. |
| Ctrl+Left, Ctrl+Right | Previous or next track. |
| F | Open or close the full now playing view. |
| Ctrl+, | Open the settings. |
| Escape | Close the dialog, menu or view opened last. |
| Alt+Left, Alt+Right | Back or forward through the pages. |
| Mouse side buttons | Back or forward through the pages. |

Search this page (Ctrl+F) and Search everything (Ctrl+Shift+F) can be changed in Settings > General > Keyboard shortcuts, which also lists the fixed keys.

## Text templates

The Text element of the now-playing surfaces and `dmusic status --format` share one syntax:

| | |
|---|---|
| `%field%` | The field's value. An unknown name stays as typed. |
| `%a\|b%` | The first of the fields with a value. |
| `[ … ]` | Printed only if a field inside has a value: `%album%[ (%year%)]`. |
| `'…'` | Literal text, for `%`, `[`, `]` and `\|`. `''` is an apostrophe. |

Fields: `title`, `artist`, `artists`, `album`, `albumartist`, `composer`, `genre`, `year`, `tracknumber`, `discnumber`, `duration`, `rating`, `playcount`, `library`, `format`, `bitrate`, `added`, and `playingfrom` for the playing track. The CLI adds `state` (`playing`, `paused`, `stopped`).

## Scripts and status bars

`dmusic status --format '%artist% - %title%'` prints one line. `dmusic watch --format '…'` prints one on every track or play state change until Ctrl+C, and exits with an error when the daemon stops. Without `--format` each line is a JSON event. Neither starts the player: with no daemon running they print nothing and fail, so a bar that retries picks the player up once it runs. A waybar module:

```json
"custom/dmusic": {
    "exec": "dmusic watch --format '[%artist% - %title%]'",
    "restart-interval": 5
}
```
