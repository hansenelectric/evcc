<template>
	<GenericModal id="aboutModal" @opened="acknowledge">
		<template #title>
			<a :href="websiteUrl" target="_blank" rel="noopener noreferrer">
				<BrandLogo :custom-logo="customLogo" :custom-brand="customBrand" />
			</a>
		</template>
		<div v-if="updateStarted && uploadError">
			<p class="text-danger mb-0">
				{{ $t("footer.version.modalUpdateFailed", { error: uploadError }) }}
			</p>
		</div>
		<div v-else-if="updateStarted">
			<p>{{ $t("footer.version.modalUpdateStarted") }}</p>
			<div class="progress my-3">
				<div
					class="progress-bar progress-bar-striped progress-bar-animated"
					role="progressbar"
					:style="{ width: `${uploadProgress ?? 100}%` }"
				></div>
			</div>
			<p>{{ updateStatus }} {{ uploadMessage }}</p>
		</div>
		<div v-else>
			<table class="about-table">
				<tbody>
					<tr>
						<th>
							{{
								evccVersion
									? $t("footer.version.labelEditionVersion")
									: $t("footer.version.labelVersion")
							}}
						</th>
						<td v-if="development">---</td>
						<td v-else>
							<div class="d-flex flex-wrap column-gap-2 align-items-baseline">
								<a
									class="text-nowrap"
									:class="{ 'edition-link': evccVersion }"
									:href="nightly ? githubCommitUrl : releaseNotesUrl(installed)"
									target="_blank"
									rel="noopener noreferrer"
								>
									{{ shortVersion }}
								</a>
								<Badge v-if="newVersionAvailable" variant="edition">
									{{ $t("footer.version.availableLong") }}
								</Badge>
								<Badge v-else-if="!nightly" variant="muted">
									{{ $t("footer.version.latestVersion") }}
								</Badge>
							</div>
						</td>
					</tr>
					<tr v-if="evccVersion" data-testid="evcc-version">
						<th>{{ $t("footer.version.labelEvccVersion") }}</th>
						<td>
							<div class="d-flex flex-wrap column-gap-2 align-items-baseline">
								<a
									class="text-nowrap"
									:href="evccReleaseUrl"
									target="_blank"
									rel="noopener noreferrer"
								>
									v{{ evccVersion }}
								</a>
								<Badge v-if="availableEvccVersion">
									{{ $t("footer.version.availableLong") }}
								</Badge>
								<Badge v-else-if="canCheck" variant="muted">
									{{ $t("footer.version.latestVersion") }}
								</Badge>
							</div>
							<small v-if="availableEvccVersion" class="d-block evcc-gray">
								{{
									$t("footer.version.evccUpdateHint", {
										version: availableEvccVersion,
									})
								}}
							</small>
						</td>
					</tr>
					<tr>
						<th>{{ $t("footer.version.labelRelease") }}</th>
						<td>{{ releaseName }}</td>
					</tr>
					<tr>
						<th>{{ $t("footer.version.labelWebsite") }}</th>
						<td>
							<a :href="websiteUrl" target="_blank" rel="noopener noreferrer">
								{{ websiteDomain }}
							</a>
						</td>
					</tr>
					<tr v-if="customPhone">
						<th>{{ $t("footer.version.labelPhone") }}</th>
						<td>
							<a :href="phoneUrl">{{ customPhone }}</a>
						</td>
					</tr>
					<tr v-if="customEmail">
						<th>{{ $t("footer.version.labelEmail") }}</th>
						<td>
							<a :href="`mailto:${customEmail}`">{{ customEmail }}</a>
						</td>
					</tr>
				</tbody>
			</table>

			<div v-if="canCheck" class="mt-3 d-flex flex-wrap align-items-center gap-3">
				<button
					type="button"
					class="btn btn-sm btn-outline-secondary"
					data-testid="check-update"
					:disabled="checking"
					@click="checkForUpdate"
				>
					{{
						checking
							? $t("footer.version.checking")
							: $t("footer.version.checkForUpdates")
					}}
				</button>
				<span v-if="checkResult" role="status" :class="{ 'text-danger': checkFailed }">
					{{ checkResult }}
				</span>
			</div>

			<!-- changelog -->
			<template v-if="newVersionAvailable">
				<hr />
				<h6>{{ $t("footer.version.modalNextRelease") }}</h6>
				<!-- oxlint-disable vue/no-v-html -->
				<div v-if="releaseNotes" class="release-notes" v-html="cleanedReleaseNotes"></div>
				<!-- oxlint-enable vue/no-v-html -->
				<p v-else>
					{{ $t("footer.version.modalNoReleaseNotes") }}
					<a :href="releaseNotesUrl(availableVersion)">GitHub</a>.
				</p>
			</template>

			<!-- update actions -->
			<template v-if="newVersionAvailable">
				<div class="d-flex justify-content-end mt-3">
					<button
						v-if="hasUpdater"
						type="button"
						class="btn btn-primary edition-button"
						@click="update"
					>
						{{ $t("footer.version.modalUpdateNow") }}
					</button>
					<a
						v-else
						:href="releaseNotesUrl(availableVersion)"
						target="_blank"
						rel="noopener noreferrer"
						class="btn btn-outline-primary"
					>
						{{ $t("footer.version.modalViewOnGitHub") }}
					</a>
				</div>
			</template>

			<!-- open source -->
			<hr />
			<p
				class="mb-0 d-flex justify-content-between align-items-center flex-wrap column-gap-2 row-gap-1"
			>
				<span v-if="customLogo" class="d-flex align-items-center gap-2">
					<span>{{ $t("footer.version.poweredBy") }}</span>
					<a
						:href="evccWebsiteUrl"
						target="_blank"
						rel="noopener noreferrer"
						class="d-flex"
						aria-label="evcc"
					>
						<Logo class="footer-logo" />
					</a>
				</span>
				<i18n-t v-else keypath="footer.version.madeByCommunity" tag="span">
					<a
						:href="githubRepoUrl"
						target="_blank"
						rel="noopener noreferrer"
						class="text-nowrap"
						>{{ $t("footer.version.community") }}</a
					>
				</i18n-t>
				<a
					class="evcc-gray"
					:href="githubDependenciesUrl"
					target="_blank"
					rel="noopener noreferrer"
					>{{ $t("footer.version.openSource") }}</a
				>
			</p>
		</div>
	</GenericModal>
</template>

<script lang="ts">
import GenericModal from "./Helper/GenericModal.vue";
import "@h2d2/shopicons/es/regular/gift";
import "@h2d2/shopicons/es/filled/heart";
import Logo from "./Footer/Logo.vue";
import BrandLogo from "./BrandLogo.vue";
import Badge from "./Helper/Badge.vue";
import api from "@/api";
import settings from "@/settings";
import { showUpdating } from "@/restart";
import { extractHostname } from "@/utils/extractDomain";
import {
	isDevelopment,
	isNightly,
	getReleaseName,
	getShortVersion,
	isNewVersionAvailable,
} from "@/utils/version";
import { defineComponent } from "vue";

const GITHUB_REPO = "https://github.com/evcc-io/evcc";
const RELEASE_REPO = "https://github.com/hansenelectric/evcc";
const EVCC_WEBSITE = "https://evcc.io/";

export default defineComponent({
	name: "AboutModal",
	components: { GenericModal, Logo, BrandLogo, Badge },
	props: {
		installed: { type: String, default: "" },
		commit: { type: String, default: "" },
		availableVersion: String,
		evccVersion: String,
		availableEvccVersion: String,
		releaseNotes: String,
		hasUpdater: Boolean,
		uploadMessage: String,
		uploadProgress: Number,
		uploadError: String,
		customLogo: Boolean,
		customBrand: String,
		customWebsite: String,
		customEmail: String,
		customPhone: String,
	},
	data() {
		return {
			updateStarted: false,
			updateStatus: "",
			checking: false,
			checkDone: false,
			checkFailed: false,
		};
	},
	computed: {
		development() {
			return isDevelopment(this.installed);
		},
		shortVersion() {
			return getShortVersion(this.installed);
		},
		nightly() {
			return isNightly(this.installed);
		},
		canCheck() {
			return !this.development && !this.nightly;
		},
		checkResult() {
			if (this.checking || !this.checkDone) return "";
			if (this.checkFailed) return this.$t("footer.version.checkFailed");
			// new versions are shown above
			if (this.newVersionAvailable || this.availableEvccVersion) return "";
			return this.$t("footer.version.noUpdates");
		},
		evccReleaseUrl() {
			const version = this.availableEvccVersion || this.evccVersion;
			return `${GITHUB_REPO}/releases/tag/${version}`;
		},
		releaseName() {
			return getReleaseName(this.installed);
		},
		websiteUrl() {
			return this.customWebsite || EVCC_WEBSITE;
		},
		websiteDomain() {
			return extractHostname(this.websiteUrl);
		},
		phoneUrl() {
			// strip separators for RFC 3966 tel: uri
			return `tel:${(this.customPhone || "").replace(/[^+\d]/g, "")}`;
		},
		githubRepoUrl() {
			return GITHUB_REPO;
		},
		evccWebsiteUrl() {
			return EVCC_WEBSITE;
		},
		githubDependenciesUrl() {
			return `${GITHUB_REPO}/network/dependencies`;
		},
		githubCommitUrl() {
			return `${RELEASE_REPO}/commit/${this.commit}`;
		},
		cleanedReleaseNotes() {
			if (!this.releaseNotes) return "";
			return this.releaseNotes.replaceAll("<h2>Changelog</h2>", "");
		},
		newVersionAvailable() {
			return isNewVersionAvailable(this.installed, this.availableVersion);
		},
	},
	methods: {
		async update() {
			try {
				await api.post("update");
				this.updateStatus = this.$t("footer.version.modalUpdateStatusStart");
				this.updateStarted = true;
				showUpdating();
			} catch (e) {
				this.updateStatus = `${this.$t("footer.version.modalUpdateStatusStart")} ${e}`;
			}
		},
		releaseNotesUrl(version?: string) {
			// first release with a letter, see hansen-electric.yml
			const tag = version === "0.321.1.A" ? "0.321.1.3-HE" : version;
			return `${RELEASE_REPO}/releases/tag/${tag}`;
		},
		async checkForUpdate() {
			this.checking = true;
			this.checkFailed = false;
			try {
				// new versions arrive via websocket
				await api.post("update/check");
			} catch (e) {
				console.warn("update check failed", e);
				this.checkFailed = true;
			}
			this.checking = false;
			this.checkDone = true;
		},
		acknowledge() {
			if (!this.newVersionAvailable) return;
			settings.lastAcknowledgedVersion = this.availableVersion!;
		},
	},
});
</script>

<style scoped>
.footer-logo {
	height: 1rem;
}
/* Hansen Electric blue */
.edition-link {
	color: #53a9ff;
}
.edition-button,
.edition-button:hover,
.edition-button:focus,
.edition-button:active {
	background-color: #53a9ff !important;
	border-color: #53a9ff !important;
	color: #151515 !important;
}
.edition-button:hover,
.edition-button:active {
	background-color: #67b3ff !important;
	border-color: #67b3ff !important;
}
.about-table th {
	padding-right: 1rem;
	font-weight: normal;
	white-space: nowrap;
	vertical-align: top;
}
.about-table td {
	vertical-align: top;
}
.release-notes :deep(h1) {
	font-size: 1.5rem;
	font-weight: bold;
	margin: 2rem 0 1rem;
	text-transform: none;
}
.release-notes :deep(h2) {
	font-size: 1.25rem;
	font-weight: bold;
}
.release-notes :deep(h3) {
	font-size: 1rem;
	font-weight: bold;
}
.release-notes :deep(h1:first-child) {
	margin-top: 0;
}
</style>
