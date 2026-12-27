<?php
// The words of Sifruno's sign-in plugin. A language without a file here gets
// these.

$labels = [];
$labels['wrong'] = 'This address and password do not go together. Check both and try again. Whoever runs the email of your website can set a new password.';
$labels['stale'] = 'The sign-in page was open for too long, or your browser refused its cookie. Try again.';
$labels['wholeaddress'] = 'That is not a whole email address. Type all of it, such as name@example.com.';
$labels['toomanyvisitor'] = 'Too many wrong passwords came from your internet connection, so nobody there can sign in for a while. That keeps strangers from guessing passwords. Try again in $wait.';
$labels['toomanymailbox'] = 'Too many wrong passwords were tried for this address, so nobody can sign in to it for a while. That keeps strangers from guessing passwords. Try again in $wait.';
$labels['unreachable'] = 'Webmail cannot reach the mail server now, so it could not check your password. Try again in a few minutes. If it stays like this, tell your hosting provider.';
$labels['cannotcount'] = 'Webmail cannot count sign-ins now, and without that it lets nobody in. Tell your hosting provider that webmail cannot write its sign-in database.';
$labels['minute'] = '$n minute';
$labels['minutes'] = '$n minutes';
$labels['hours'] = '$n hours';
