# Magic Pub Ball

Can't decide where to go? Shake the beer bottle until it explodes, and it tells you which pub to visit. Like a Magic 8 Ball, but messier.

| Set your range | Shake | Boom | Go |
|---|---|---|---|
| ![Start screen with location, range and time](docs/start.png) | ![Foam rising in the bottle](docs/shaking.png) | ![The bottle exploding](docs/boom.png) | ![A beer mat with the chosen pub](docs/beer-mat.png) |

<img src="docs/beer-mat.png" alt="The answer on a beer mat" width="800">

## Run it

Needs Go 1.26 or newer.

```sh
go run .
```

Open <http://localhost:8080>, enter a city or address, set the range in km, and drag the bottle around. There is a button if you'd rather have it shaken for you.

To build a binary instead:

```sh
go build -o magic_pub_ball .
./magic_pub_ball
```

The web files are embedded, so you can move the binary anywhere. Press Ctrl+C to stop it.

| Variable | Default | |
|---|---|---|
| `GOOGLE_MAPS_API_KEY` | none | Use Google Maps instead of OpenStreetMap. |
| `ADDR` | `localhost:8080` | Address to listen on. |

## How it picks

1. It looks up the place you typed and finds the pubs within your range (0.1 to 50 km).
2. It keeps the ones that are open right now, or at the date and time you chose. Times are local to the pub.
3. It picks one at random. Shake again and you get a different one, if more are open.

Pubs with missing or unreadable opening hours are never picked. The page tells you how many were skipped.

Your location and range are saved in a cookie. The date and time are not.

## Where the pubs come from

**OpenStreetMap** is the default and needs no key. Many pubs there have no opening hours, and public holidays are not taken into account. It uses the free public Nominatim and Overpass servers, which are fine for personal use but not for a busy site.

**Google Maps** is used when `GOOGLE_MAPS_API_KEY` is set. Enable *Places API (New)* for the key. Google may charge for these requests. Its hours for the coming days include holidays. Google returns at most 20 pubs per search, so the app combines the 20 most popular with the 20 nearest.

## Shaking a phone

You can shake the phone itself, but browsers only allow motion sensors over HTTPS, so put the app behind an HTTPS proxy for that. Dragging the bottle works everywhere.

## Tests

```sh
go test ./...
```

Map data © [OpenStreetMap contributors](https://www.openstreetmap.org/copyright).
