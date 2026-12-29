# Uploading keys

How the upload link and the fingerprint from `init app` and `keys show` are made. You need this only to build a page or program that reads them.

## The link

It opens the portal's Upload Keys page with the keys filled in. Portals don't have this page yet:

```
https://<portal>/dashboard/upload-keys?app=<slug>&v=<key version>&until=<YYYY-MM-DD, UTC>&ed=<key>&rsa=<key>
```

`<portal>` is scheme and host of the bank's `--rapidUrl`. Each key is its DER bytes in unpadded base64url. The user logs in, chooses the business, and installs the keys on the application or on one or more of its linked accounts.

## The fingerprint

The fingerprint lets the user check that the portal got the same keys. The portal computes the same value: SHA-256 of these five lines, each ending in `\n`, then the first 80 bits in Crockford base32, in groups of four, for example `GWCA-PAB1-HDRV-GQKF`.

```
key_version=<key version>
ed25519_public_key=<ED25519 key DER, standard base64>
ed25519_key_valid_until=<until>T00:00:00Z
rsa_public_key=<RSA key DER, standard base64>
rsa_key_valid_until=<until>T00:00:00Z
```

`<until>` is the date in the link, the UTC date of the earlier of the two keys' expiry. The portal sends a date as midnight UTC. The code is in `pkg/keyupload`.

## A bank's fingerprint

A bank's public keys have a fingerprint too, to compare with one the bank gives. It is computed the same way, from these two lines, each ending in `\n`:

```
ed25519_public_key=<ED25519 key DER, standard base64>
rsa_public_key=<RSA key DER, standard base64>
```
