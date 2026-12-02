import sys, hashlib

# Ed25519 验签（RFC 8032）。用于本机 openssl 低于 3.0、不支持 -rawin 的情况。
p = 2**255 - 19
q = 2**252 + 27742317777372353535851937790883648493
d = -121665 * pow(121666, p - 2, p) % p
I = pow(2, (p - 1) // 4, p)


def xrecover(y):
    xx = (y * y - 1) * pow(d * y * y + 1, p - 2, p)
    x = pow(xx, (p + 3) // 8, p)
    if (x * x - xx) % p != 0:
        x = (x * I) % p
    if x % 2 != 0:
        x = p - x
    return x


By = 4 * pow(5, p - 2, p) % p
B = (xrecover(By), By, 1, xrecover(By) * By % p)


def edwards(P, Q):
    x1, y1, z1, t1 = P
    x2, y2, z2, t2 = Q
    a = (y1 - x1) * (y2 - x2) % p
    b = (y1 + x1) * (y2 + x2) % p
    c = t1 * 2 * d * t2 % p
    dd = z1 * 2 * z2 % p
    e = b - a
    f = dd - c
    g = dd + c
    h = b + a
    return (e * f % p, g * h % p, f * g % p, e * h % p)


def scalarmult(P, e):
    result = (0, 1, 1, 0)
    base = P
    while e > 0:
        if e & 1:
            result = edwards(result, base)
        base = edwards(base, base)
        e >>= 1
    return result


def encodepoint(P):
    x, y, z, t = P
    zi = pow(z, p - 2, p)
    x = x * zi % p
    y = y * zi % p
    bits = [(y >> i) & 1 for i in range(255)] + [x & 1]
    out = bytearray(32)
    for i, bit in enumerate(bits):
        out[i // 8] |= bit << (i % 8)
    return bytes(out)


def decodepoint(data):
    y = int.from_bytes(data, "little")
    y &= (1 << 255) - 1
    x = xrecover(y)
    if (x & 1) != (data[31] >> 7):
        x = p - x
    point = (x, y, 1, x * y % p)
    if not oncurve(point):
        raise ValueError("点不在曲线上")
    return point


def oncurve(P):
    x, y, z, t = P
    x = x * pow(z, p - 2, p) % p
    y = y * pow(z, p - 2, p) % p
    return (-x * x + y * y - 1 - d * x * x * y * y) % p == 0


def verify(pub, msg, sig):
    if len(pub) != 32 or len(sig) != 64:
        return False
    try:
        R = decodepoint(sig[:32])
        A = decodepoint(pub)
    except ValueError:
        return False
    S = int.from_bytes(sig[32:], "little")
    if S >= q:
        return False
    h = int.from_bytes(hashlib.sha512(sig[:32] + pub + msg).digest(), "little") % q
    return encodepoint(scalarmult(B, S)) == encodepoint(edwards(R, scalarmult(A, h)))


if __name__ == "__main__":
    pub = bytes.fromhex(sys.argv[1])
    msg = open(sys.argv[2], "rb").read()
    sig = open(sys.argv[3], "rb").read()
    sys.exit(0 if verify(pub, msg, sig) else 1)
