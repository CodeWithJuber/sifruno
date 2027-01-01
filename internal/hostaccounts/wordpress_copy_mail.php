<?php
/*
Plugin Name: Sifruno test copy
Description: Holds every mail this test copy would send through WordPress, and leaves its queued jobs alone. Delete this file to let the copy send mail.
*/
add_filter( 'pre_wp_mail', '__return_false', PHP_INT_MAX );
add_filter( 'action_scheduler_allow_async_request_runner', '__return_false', PHP_INT_MAX );
// WordPress before 5.7 does not ask that filter.
if ( version_compare( $GLOBALS['wp_version'], '5.7', '<' ) && ! function_exists( 'wp_mail' ) ) {
	function wp_mail() {
		return false;
	}
}
