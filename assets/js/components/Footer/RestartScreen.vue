<template>
	<Transition name="restart-screen">
		<!-- keep rendered, the logo can't be loaded once the server is gone -->
		<div
			v-show="visible"
			class="restart-screen p-4 text-center"
			data-testid="restart-screen"
			role="status"
		>
			<div class="restart-logo mb-5"><BrandLogo /></div>
			<h4 class="mb-4">{{ title }}</h4>
			<div class="progress mb-3">
				<div
					class="progress-bar progress-bar-striped progress-bar-animated"
					:style="{ width: `${progress}%` }"
				></div>
			</div>
			<div class="evcc-gray" data-testid="restart-step">{{ step }}</div>
			<div class="evcc-gray slow mt-2">
				<span v-if="slow">{{ $t("offline.slow") }}</span>
			</div>
		</div>
	</Transition>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import BrandLogo from "../BrandLogo.vue";

export type RestartPhase = "stopping" | "updating" | "restarting" | "starting";

const SLOW_AFTER = 60_000;

const PROGRESS: Record<RestartPhase, number> = {
	stopping: 20,
	updating: 60,
	restarting: 60,
	starting: 95,
};

export default defineComponent({
	name: "RestartScreen",
	components: { BrandLogo },
	props: {
		phase: { type: String as PropType<RestartPhase> },
	},
	data() {
		return {
			// phase shown while fading out
			lastPhase: "stopping" as RestartPhase,
			slow: false,
			slowTimeout: undefined as number | undefined,
			// starts empty so that the bar moves from the beginning
			progress: 0,
		};
	},
	computed: {
		visible() {
			return !!this.phase;
		},
		title() {
			return this.$t(
				this.lastPhase === "updating" ? "offline.updateTitle" : "offline.restartTitle"
			);
		},
		step() {
			return this.$t(`offline.step.${this.lastPhase}`);
		},
	},
	watch: {
		visible: {
			immediate: true,
			handler(visible: boolean) {
				window.clearTimeout(this.slowTimeout);
				this.slow = false;
				if (visible) {
					this.slowTimeout = window.setTimeout(() => (this.slow = true), SLOW_AFTER);
				}
			},
		},
		phase: {
			immediate: true,
			handler(phase?: RestartPhase, prev?: RestartPhase) {
				if (!phase) {
					this.progress = 100;
					return;
				}
				this.lastPhase = phase;
				if (!prev) {
					this.progress = 0;
				}
				window.setTimeout(() => {
					if (this.phase === phase) this.progress = PROGRESS[phase];
				}, 50);
			},
		},
	},
	unmounted() {
		window.clearTimeout(this.slowTimeout);
	},
});
</script>

<style scoped>
.restart-screen {
	/* no utility class, it would win over v-show */
	display: flex;
	flex-direction: column;
	align-items: center;
	justify-content: center;
	position: fixed;
	inset: 0;
	/* above modals */
	z-index: 1080;
	background: var(--evcc-background);
	color: var(--evcc-default-text);
}
.restart-logo :deep(.custom-logo) {
	height: 7rem;
}
.restart-logo :deep(.logo) {
	height: 4rem;
}
.progress {
	width: min(22rem, 100%);
	height: 0.75rem;
	background-color: var(--evcc-gray-25);
}
.progress-bar {
	background-color: var(--evcc-dark-green);
	/* steps take a few seconds, keep moving in between */
	transition: width 8s cubic-bezier(0.1, 0.7, 0.3, 1);
}
.slow {
	min-height: 1.5em;
}
.restart-screen-leave-active {
	transition: opacity var(--evcc-transition-medium) ease-in;
}
.restart-screen-leave-active .progress-bar {
	background-color: var(--evcc-dark-green);
	transition-duration: 0.2s;
}
.restart-screen-leave-to {
	opacity: 0;
}
</style>
