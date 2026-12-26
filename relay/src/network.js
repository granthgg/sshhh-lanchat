/**
 * What to count connections by: the address, or for IPv6 its first 64 bits. One
 * customer gets at least that many addresses, and could use a new one each time.
 */
export function network(ip) {
  if (!ip.includes(":")) return ip;
  const [head, tail] = ip.split("::"); // "::" stands for a run of zero groups
  const groups = head ? head.split(":") : [];
  if (tail !== undefined) {
    const last = tail ? tail.split(":") : [];
    while (groups.length + last.length < 8) groups.push("0");
    groups.push(...last);
  }
  return groups.slice(0, 4).map((g) => parseInt(g, 16).toString(16)).join(":");
}
