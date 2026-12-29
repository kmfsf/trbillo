# Trbillo in a container

One image, one volume:

    ghcr.io/kmfsf/trbillo:latest      (amd64 and arm64)

The volume at `/data` holds the SQLite database, which is everything Trbillo
stores. Run one container per volume.

## Railway

The quick way is the template, which sets up all of the below and generates the
admin password (find it in the service's **Variables**):

**https://railway.com/deploy/trbillo**

(`railway-template.md` is the template's text.) To set a service up by hand
instead:

1. **New ▸ Docker Image**, enter `ghcr.io/kmfsf/trbillo:latest`. The first
   deployment stops and asks for a volume: without one, Railway would empty
   the boards at every deploy.
2. Right-click the project canvas ▸ **Volume**, choose the service, mount path
   `/data`.
3. In the service's **Variables**: `TRBILLO_ADMIN_PASSWORD` (8 characters or
   more) and `PORT=8080`.
4. **Settings ▸ Networking ▸ Generate Domain**, port 8080.
5. **Settings ▸ Deploy ▸ Healthcheck Path**: `/healthz`.
6. Deploy, then open the domain and see "First sign-in" below.

An update is a redeploy of the image. It is a short interruption, since a
volume belongs to one deployment at a time.

## Plain Docker

```bash
docker run -d --name trbillo --restart unless-stopped \
    -p 127.0.0.1:8080:8080 -v trbillo:/data \
    -e TRBILLO_ADMIN_PASSWORD='choose one' \
    -e CLIENT_IP_HEADER=X-Forwarded-For \
    ghcr.io/kmfsf/trbillo:latest
```

It speaks plain HTTP on 8080. Put an HTTPS proxy in front that passes the
original `Host` on, as Caddy does:

    boards.example.com {
        reverse_proxy 127.0.0.1:8080
    }

To update, `docker pull` the image, remove the container and run the same
command again.

## First sign-in

Sign in as `admin` with the password you set. The admin account manages
people and doesn't have boards of its own, so create a team and use its
invitation code to register your own account, or add accounts under Users.

Nobody else can register until you give them a code. The image starts the
`PUBLIC` team, whose accounts are 30-day trials, with a random code instead of
the well-known `PUBLIC`; the admin panel's Teams tab shows it and can change
it.

## Commands

`trbilloctl` runs the program's commands on the container's database:

```bash
docker exec -it trbillo trbilloctl -reset-password alice
docker exec -it trbillo trbilloctl -set-admin        # a new admin password
```

## Settings

| Variable | |
|---|---|
| `TRBILLO_ADMIN_PASSWORD` | Needed for the first start, and only read then. Changing it later changes nothing; use `trbilloctl -set-admin`. |
| `PUBLIC_CODE` | First start only: the PUBLIC team's code. Random if not set. |
| `PORT` | The port to listen on, 8080 by default. |
| `BASE_PATH` | A URL prefix such as `/trbillo`. None by default. |
| `CLIENT_IP_HEADER` | The header your proxy puts the visitor's address in, for the limit on sign-in attempts. Without it everyone shares one limit. Set it only when the container can't be reached except through a proxy that overwrites the header. On Railway it is `X-Real-IP`. |

## Backups

Stop the container and copy the volume, or use the platform's volume backups.

## Publishing the image

GitHub builds it (`.github/workflows/docker.yml`). A push that touches the
image's files builds and tests it with `scripts/docker-smoke.sh`. Running the
workflow by hand, or pushing a `v*` tag, also publishes it:

```bash
gh workflow run docker.yml --ref main
```
