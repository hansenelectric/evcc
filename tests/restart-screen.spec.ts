import { test, expect } from "@playwright/test";
import { start, stop, restart, baseUrl } from "./evcc";
import { newLoadpoint, addDemoCharger, LoadpointType, finishLoadpoint } from "./utils";

test.use({ baseURL: baseUrl() });

test.afterEach(async () => {
  await stop();
});

const LOGO = "packaging/hansen-electric/logo";
const FLAGS = [
  "--disable-auth",
  "--disable-onboarding",
  "--custom-logo-light",
  `${LOGO}-light.svg`,
  "--custom-logo-dark",
  `${LOGO}-dark.svg`,
];

test("shows logo and progress until the server is back", async ({ page }) => {
  await start(undefined, undefined, FLAGS);
  await page.goto("/#/config");

  await newLoadpoint(page, "Carport", LoadpointType.Charging);
  await addDemoCharger(page);
  await finishLoadpoint(page);

  const screen = page.getByTestId("restart-screen");
  const step = page.getByTestId("restart-step");
  await expect(screen).toBeHidden();

  await page.getByTestId("bottom-banner").getByRole("button", { name: "Restart" }).click();
  await expect(screen).toBeVisible();
  await expect(step).toHaveText("Waiting for evcc to come back");

  // logo was loaded before the server went away
  const logo = screen.locator("img:visible");
  await expect(logo).toHaveCount(1);
  expect(await logo.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);

  await restart(undefined, FLAGS, true);
  await expect(screen).toBeHidden();
  await expect(page.getByTestId("offline-indicator")).toHaveAttribute("aria-hidden", "true");
});
