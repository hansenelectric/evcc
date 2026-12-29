Better suggestions and limits for heat pumps.

- The boost and dim suggestions only dim when heat is expected to be needed, and last from 30 minutes up to the hours set as flexibility. They still change nothing on the heat pump.
- New setting "Dim at most" for heat pumps: the hours in a row it may suggest dimming. 0 means it only suggests boosting.
- evcc writes each boost and dim plan to its log, so plans can be compared with what the heat pump did.
- The heat pump cards show the temperature the heat pump is currently aiming for as the limit (NIBE F-series).

Suggestions require a sponsor token and the experimental optimizer.

Based on the evcc development version of 27 December 2026. evcc is made by the [evcc community](https://evcc.io), MIT license.
