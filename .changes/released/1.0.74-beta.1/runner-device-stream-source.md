---
category: Fixed
---

- Local Runner derives a stable per-device personal stream `sourceId` from the local `deviceId`, allowing multiple devices logged into the same account to receive task wake-up events concurrently while same-device Runners continue sharing one local event bus.
