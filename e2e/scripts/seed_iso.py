"""Write a cloud-init NoCloud seed ISO (volume label cidata) from a directory
holding user-data and meta-data: seed_iso.py DIR OUT."""

import io
import sys

import pycdlib


def main(src, out):
    iso = pycdlib.PyCdlib()
    iso.new(interchange_level=3, joliet=3, rock_ridge="1.09", vol_ident="cidata")
    for name in ("user-data", "meta-data"):
        with open(f"{src}/{name}", "rb") as f:
            data = f.read()
        iso.add_fp(io.BytesIO(data), len(data), "/" + name.replace("-", "").upper() + ".;1",
                   rr_name=name, joliet_path="/" + name)
    iso.write(out)
    iso.close()


if __name__ == "__main__":
    main(*sys.argv[1:])
