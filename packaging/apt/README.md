# apt repository

`scripts/release/build-apt-repo.sh` turns the release's `.deb` files into a
signed repository (`dists/stable/{Release,InRelease,Release.gpg}`,
`pool/main/…`). The owner uploads the output directory to the host of their
choice; nothing is published from the script.

Client setup (replace `<url>` with the host):

```sh
curl -fsSL <url>/graphlume.gpg | sudo tee /etc/apt/keyrings/graphlume.asc >/dev/null
echo "deb [signed-by=/etc/apt/keyrings/graphlume.asc] <url> stable main" | sudo tee /etc/apt/sources.list.d/graphlume.list
sudo apt update && sudo apt install graphlume
```
